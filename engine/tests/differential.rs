//! Runs the language-independent differential corpus in
//! `conformance/differential/` -- see that directory's own README for why
//! it is a second, JSON-only corpus layer, distinct from `../reader/`'s and
//! `../canonicalize/`'s YAML vectors: it exists to check whether the F6-F9
//! primitives agree across languages given an already-parsed value, not
//! whether the two languages' YAML readers agree with each other.

use std::fs;
use std::path::{Path, PathBuf};

use cic_primitive_engine::plan::evaluate_checked;
use cic_primitive_engine::{bind_schema_identity, schema_digest};
use cic_primitive_engine::{
    build_verdict, classify_field_value, conformance_plan_digest, evaluate, evaluate_verdict,
    materialized_object_digest, observation_digest, reader, to_canonical_json,
    verdict_canonical_bytes, verify_receipt, Capability, Collection, CollectionPlan,
    CollectionTopology, CompareType, ConformancePlan, ConformanceVerdict, ConsumedField, Coverage,
    FieldEvidence, FieldPlan, FieldVerdict, IntentEvidence, MaterializedField, MaterializedObject,
    ObjectConformance, ObjectVerdict, Observation, PathBinding, Receipt, Stage,
};
use reader::Value;
use std::collections::{BTreeMap, BTreeSet};

/// Test-only: wraps a `Value::Map` fixture into a `MaterializedObject` --
/// same pattern as `plan.rs`'s and `digest_projection.rs`'s own identical
/// helpers. Used by `plan_vectors` below, which still compares both
/// languages' `evaluate` given the same intent/observed Values -- the
/// wrapping only satisfies Rust's own custody-checked entry point; the
/// Go side's own `go/plan` differential test does the identical wrapping
/// on its side. `materialized_vectors`, further down, differential-tests
/// `MaterializedObject`/`go/materialized` directly, rather than only
/// indirectly through `evaluate`.
fn object_from_value(
    v: &Value,
    evidence_of: impl Fn(&str, Value) -> FieldEvidence,
) -> MaterializedObject {
    let Value::Map(m) = v else {
        panic!("expected a mapping")
    };
    let mut fields = BTreeMap::new();
    let mut keys = BTreeSet::new();
    for k in m.keys() {
        let val = m.get(k).expect("key came from this map's own key list");
        keys.insert(k.to_string());
        fields.insert(
            k.to_string(),
            MaterializedField {
                capability: Capability::Implemented,
                evidence: evidence_of(k, val.clone()),
            },
        );
    }
    MaterializedObject::try_new(fields, &keys)
        .expect("a fixture's own key set is trivially complete against itself")
}

fn intent_object(v: &Value) -> MaterializedObject {
    object_from_value(v, |_, val| {
        FieldEvidence::Intent(IntentEvidence::Authored(Some(val)))
    })
}

/// Derives each field's REAL coverage from `obs` -- review-caught on PR
/// #41; see `plan.rs`'s identical helper for why this must match
/// `Observation` by construction, not be wrapped as unconditionally
/// `Observed`. A `Value::Seq` field is a collection container, detected
/// structurally rather than by name, and stays unconditionally `Observed`
/// for the navigability reason `plan.rs`'s own doc comment gives.
fn observed_object(v: &Value, obs: &Observation) -> MaterializedObject {
    object_from_value(v, |k, val| {
        let cf = if matches!(val, Value::Seq(_)) {
            ConsumedField::Observed(val)
        } else {
            match obs.coverage(&format!("/{k}")) {
                Coverage::Observed => ConsumedField::Observed(val),
                Coverage::Absent => ConsumedField::Absent,
                Coverage::Unobserved => ConsumedField::Unobserved,
                Coverage::Unknown => ConsumedField::Unknown,
            }
        };
        FieldEvidence::Observation(cf)
    })
}

fn corpus_root() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .parent()
        .expect("engine/ has a parent")
        .join("conformance")
        .join("differential")
}

struct Vector {
    name: String,
    input: Value,
    expected: Value,
}

fn load_vectors(group: &str) -> Vec<Vector> {
    let dir = corpus_root().join(group);
    let mut dirs: Vec<PathBuf> = fs::read_dir(&dir)
        .unwrap_or_else(|e| panic!("{}: {e}", dir.display()))
        .filter_map(|e| e.ok().map(|e| e.path()))
        .filter(|p| p.is_dir())
        .collect();
    dirs.sort();

    dirs.into_iter()
        .map(|dir| {
            let name = dir.file_name().unwrap().to_string_lossy().to_string();
            let input_bytes = fs::read(dir.join("input.json"))
                .unwrap_or_else(|e| panic!("{name}: input.json: {e}"));
            let expected_bytes = fs::read(dir.join("expected.json"))
                .unwrap_or_else(|e| panic!("{name}: expected.json: {e}"));
            let input = reader::parse(&input_bytes, Stage::Read, "$", "input.json")
                .unwrap_or_else(|e| panic!("{name}: input.json failed to parse: {e}"));
            let expected = reader::parse(&expected_bytes, Stage::Read, "$", "expected.json")
                .unwrap_or_else(|e| panic!("{name}: expected.json failed to parse: {e}"));
            Vector {
                name,
                input,
                expected,
            }
        })
        .collect()
}

fn str_field<'a>(v: &'a Value, key: &str) -> &'a str {
    match map_get(v, key) {
        Some(Value::Str(s)) => s,
        _ => panic!("expected string field {key:?}"),
    }
}

fn bool_field(v: &Value, key: &str) -> bool {
    match map_get(v, key) {
        Some(Value::Bool(b)) => *b,
        _ => panic!("expected bool field {key:?}"),
    }
}

fn map_get<'a>(v: &'a Value, key: &str) -> Option<&'a Value> {
    match v {
        Value::Map(m) => m.get(key),
        _ => panic!("expected a mapping"),
    }
}

fn parse_capability(s: &str) -> Capability {
    match s {
        "implemented" => Capability::Implemented,
        "not_implemented" => Capability::NotImplemented,
        "deprecated" => Capability::Deprecated,
        other => panic!("unknown capability {other:?}"),
    }
}

fn parse_coverage(s: &str) -> Coverage {
    match s {
        "observed" => Coverage::Observed,
        "absent" => Coverage::Absent,
        "unobserved" => Coverage::Unobserved,
        "unknown" => Coverage::Unknown,
        other => panic!("unknown coverage {other:?}"),
    }
}

fn parse_compare(s: &str) -> CompareType {
    match s {
        "exact" => CompareType::Exact,
        "numeric" => CompareType::Numeric,
        other => panic!("unknown compare type {other:?}"),
    }
}

fn parse_topology(s: &str) -> CollectionTopology {
    match s {
        "atomic" => CollectionTopology::Atomic,
        "set" => CollectionTopology::Set,
        "map" => CollectionTopology::Map,
        other => panic!("unknown topology {other:?}"),
    }
}

fn str_seq_field(v: &Value, key: &str) -> Vec<String> {
    match map_get(v, key) {
        Some(Value::Seq(items)) => items
            .iter()
            .map(|item| match item {
                Value::Str(s) => s.clone(),
                _ => panic!("expected every element of {key:?} to be a string"),
            })
            .collect(),
        _ => panic!("expected sequence field {key:?}"),
    }
}

/// `conformance/differential/comparator/` -- F6's `classify_field_value`.
/// Every vector's expected `FieldVerdict` is pinned by this engine's own
/// already-decided literal (`FieldVerdict::as_str`), so a failure here means
/// the comparator itself disagrees with its own documented contract, not
/// that this test's own expectations drifted from it.
#[test]
fn comparator_vectors() {
    let vectors = load_vectors("comparator");
    assert!(
        !vectors.is_empty(),
        "differential/comparator has no vectors -- an empty corpus trivially passes"
    );

    let mut failures = Vec::new();
    let mut seen_verdicts = std::collections::BTreeSet::new();
    for v in &vectors {
        let coverage = parse_coverage(str_field(&v.input, "coverage"));
        let intent_present = bool_field(&v.input, "intent_present");
        let intent = map_get(&v.input, "intent").unwrap_or(&Value::Null);
        let observed = map_get(&v.input, "observed").unwrap_or(&Value::Null);
        let compare = parse_compare(str_field(&v.input, "compare"));

        let got = classify_field_value(coverage, intent_present, intent, observed, compare);
        let want = str_field(&v.expected, "verdict");
        seen_verdicts.insert(want.to_string());

        if got.as_str() != want {
            failures.push(format!("{}: got {}, want {want}", v.name, got.as_str()));
        }
    }

    assert!(
        failures.is_empty(),
        "{} of {} comparator vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );

    // The harness's own invariant, mirroring conformance.rs's generic
    // corpus checks: a corpus that never exercises a given verdict can't
    // actually prove either language produces it correctly.
    for verdict in [
        "CONFORMANT",
        "DRIFT",
        "OBSERVED_ABSENT",
        "UNOBSERVED",
        "NOT_COMPARABLE",
    ] {
        assert!(
            seen_verdicts.contains(verdict),
            "no vector in differential/comparator exercises verdict {verdict}"
        );
    }
}

/// `conformance/differential/collection/` -- F7's `Collection::element_key`.
/// Includes the exact negative-zero vector F12's own cross-language bugfix
/// (`collection.rs`'s `go_float_display` used to fold `-0.0` to `"0"`) was
/// found and fixed against -- landing it here means that specific
/// regression now also fails loudly for either language on its own,
/// through the identical fixture, not only through each crate's own
/// hand-written unit test.
#[test]
fn collection_vectors() {
    let vectors = load_vectors("collection");
    assert!(
        !vectors.is_empty(),
        "differential/collection has no vectors -- an empty corpus trivially passes"
    );

    let mut failures = Vec::new();
    for v in &vectors {
        let topology = parse_topology(str_field(&v.input, "topology"));
        let keys = str_seq_field(&v.input, "keys");
        let elem = map_get(&v.input, "elem").unwrap_or(&Value::Null);
        let collection = Collection { topology, keys };

        let got = collection.element_key(elem);
        let want = str_field(&v.expected, "identity");

        if got != want {
            failures.push(format!("{}: got {got:?}, want {want:?}", v.name));
        }
    }

    assert!(
        failures.is_empty(),
        "{} of {} collection vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

fn build_observation(v: &Value) -> Observation {
    let mut obs = Observation::new();
    let Some(Value::Seq(items)) = map_get(v, "observation") else {
        panic!("expected sequence field \"observation\"");
    };
    for item in items {
        let path = str_field(item, "path");
        let coverage = parse_coverage(str_field(item, "coverage"));
        obs.set(path, coverage);
    }
    obs
}

fn build_field_plan(v: &Value) -> FieldPlan {
    FieldPlan {
        path: str_field(v, "path").to_string(),
        compare: parse_compare(str_field(v, "compare")),
    }
}

fn build_seq<T>(v: &Value, key: &str, f: impl Fn(&Value) -> T) -> Vec<T> {
    match map_get(v, key) {
        Some(Value::Seq(items)) => items.iter().map(f).collect(),
        _ => panic!("expected sequence field {key:?}"),
    }
}

fn build_plan(v: &Value) -> ConformancePlan {
    let plan_v = map_get(v, "plan").unwrap_or_else(|| panic!("expected field \"plan\""));
    let scalars = build_seq(plan_v, "scalars", build_field_plan);
    let collections = build_seq(plan_v, "collections", |cp| CollectionPlan {
        path: str_field(cp, "path").to_string(),
        collection: Collection {
            topology: parse_topology(str_field(cp, "topology")),
            keys: str_seq_field(cp, "keys"),
        },
        elements: build_seq(cp, "elements", build_field_plan),
    });
    ConformancePlan {
        scalars,
        collections,
    }
}

fn fields_from_value(v: &Value) -> BTreeMap<String, String> {
    let Some(Value::Map(m)) = map_get(v, "fields") else {
        panic!("expected mapping field \"fields\"");
    };
    let mut out = BTreeMap::new();
    for k in m.keys() {
        let val = m.get(k).expect("key came from this map's own key list");
        let Value::Str(s) = val else {
            panic!("expected string value for field {k:?}");
        };
        out.insert(k.to_string(), s.clone());
    }
    out
}

/// `conformance/differential/plan/` -- F8's `evaluate`. Includes the exact
/// multi-key-identity vector F8's own review round found and fixed
/// (`resolve_path`'s inherited Relay bug, PR #28) -- intent and observed
/// deliberately differ, so a silently-failed path resolution (both sides
/// falling back to the same missing-path default) would produce a false
/// `CONFORMANT` instead of the `DRIFT` this vector actually requires.
#[test]
fn plan_vectors() {
    let vectors = load_vectors("plan");
    assert!(
        !vectors.is_empty(),
        "differential/plan has no vectors -- an empty corpus trivially passes"
    );

    let mut failures = Vec::new();
    for v in &vectors {
        let intent = map_get(&v.input, "intent").unwrap_or(&Value::Null);
        let observed = map_get(&v.input, "observed").unwrap_or(&Value::Null);
        let obs = build_observation(&v.input);
        let plan = build_plan(&v.input);

        let verdict = evaluate(
            &intent_object(intent),
            &observed_object(observed, &obs),
            &obs,
            &plan,
        );

        let want_object = str_field(&v.expected, "object");
        if verdict.object.as_str() != want_object {
            failures.push(format!(
                "{}: object: got {}, want {want_object}",
                v.name,
                verdict.object.as_str()
            ));
        }

        let got_fields: BTreeMap<String, String> = verdict
            .fields
            .iter()
            .map(|(k, fv)| (k.clone(), fv.as_str().to_string()))
            .collect();
        let want_fields = fields_from_value(&v.expected);
        if got_fields != want_fields {
            failures.push(format!(
                "{}: fields mismatch\n    got:  {got_fields:?}\n    want: {want_fields:?}",
                v.name
            ));
        }
    }

    assert!(
        failures.is_empty(),
        "{} of {} plan vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

fn build_consumed(v: &Value) -> BTreeMap<String, ConsumedField> {
    let mut out = BTreeMap::new();
    let Some(Value::Seq(items)) = map_get(v, "consumed") else {
        panic!("expected sequence field \"consumed\"");
    };
    for item in items {
        let path = str_field(item, "path").to_string();
        let coverage = parse_coverage(str_field(item, "coverage"));
        let cf = match coverage {
            Coverage::Observed => {
                let value = map_get(item, "value").unwrap_or(&Value::Null);
                ConsumedField::Observed(value.clone())
            }
            Coverage::Absent => ConsumedField::Absent,
            Coverage::Unobserved => ConsumedField::Unobserved,
            Coverage::Unknown => ConsumedField::Unknown,
        };
        out.insert(path, cf);
    }
    out
}

/// Builds a `MaterializedObject` from a `digest`-group `"object"` fixture:
/// `{"fields": [{"key", "capability", "coverage"?, "provenance"?, "value"?},
/// ...]}` -- the identical per-field shape `materialized_object_projection`
/// itself emits, so a fixture can be read directly off that function's own
/// output. `"provenance": "derived"` alongside `"coverage"` builds
/// `DerivedObservation` (B3: "a derived state field carries both...
/// simultaneously"); `"coverage"` alone builds `Observation`;
/// `"provenance"` alone builds the matching `IntentEvidence` variant.
/// `try_new`'s own custody check is incidental here, not the thing under
/// test (`materialized_vectors`, below, exercises that directly) -- every
/// fixture's own field keys trivially equal its own expected key set.
fn build_materialized_object_from_fixture(v: &Value) -> MaterializedObject {
    let Some(Value::Seq(items)) = map_get(v, "fields") else {
        panic!("expected sequence field \"fields\"");
    };
    let mut fields = BTreeMap::new();
    let mut keys = BTreeSet::new();
    for item in items {
        let key = str_field(item, "key").to_string();
        let capability = parse_capability(str_field(item, "capability"));
        let coverage = map_get(item, "coverage").map(|v| match v {
            Value::Str(s) => parse_coverage(s),
            _ => panic!("expected string field \"coverage\""),
        });
        let provenance = map_get(item, "provenance").map(|v| match v {
            Value::Str(s) => s.as_str(),
            _ => panic!("expected string field \"provenance\""),
        });
        let value = map_get(item, "value").cloned();

        let evidence = match (coverage, provenance) {
            (Some(cov), Some("derived")) => {
                FieldEvidence::DerivedObservation(fixture_consumed_field(cov, value))
            }
            (Some(cov), None) => FieldEvidence::Observation(fixture_consumed_field(cov, value)),
            (None, Some("authored")) => FieldEvidence::Intent(IntentEvidence::Authored(value)),
            (None, Some("schema_default")) => FieldEvidence::Intent(IntentEvidence::SchemaDefault(
                value.expect("schema_default always carries a value"),
            )),
            (None, Some("derived")) => FieldEvidence::Intent(IntentEvidence::Derived(
                value.expect("derived always carries a value"),
            )),
            other => panic!("field {key:?}: unsupported coverage/provenance combination {other:?}"),
        };
        keys.insert(key.clone());
        fields.insert(
            key,
            MaterializedField {
                capability,
                evidence,
            },
        );
    }
    MaterializedObject::try_new(fields, &keys)
        .expect("a fixture's own key set is trivially complete against itself")
}

fn fixture_consumed_field(coverage: Coverage, value: Option<Value>) -> ConsumedField {
    match coverage {
        Coverage::Observed => {
            ConsumedField::Observed(value.expect("observed coverage must carry a value"))
        }
        Coverage::Absent => ConsumedField::Absent,
        Coverage::Unobserved => ConsumedField::Unobserved,
        Coverage::Unknown => ConsumedField::Unknown,
    }
}

/// `conformance/differential/digest/` -- F9's `conformance_plan_digest`/
/// `observation_digest`, plus F16's `materialized_object_digest` (the
/// `"object"` fixtures). Every expected digest here was computed once from
/// the real functions in BOTH languages and confirmed byte-for-byte
/// identical before being pinned -- not invented or hand-computed -- so a
/// failure here means one language's output actually changed, not that
/// the pinned value was ever a guess.
#[test]
fn digest_vectors() {
    let vectors = load_vectors("digest");
    assert!(
        !vectors.is_empty(),
        "differential/digest has no vectors -- an empty corpus trivially passes"
    );

    let mut failures = Vec::new();
    for v in &vectors {
        let want_digest = str_field(&v.expected, "digest");
        let got_digest = if map_get(&v.input, "plan").is_some() {
            let plan = build_plan(&v.input);
            conformance_plan_digest(&plan)
                .unwrap_or_else(|e| panic!("{}: conformance_plan_digest failed: {e}", v.name))
        } else if map_get(&v.input, "consumed").is_some() {
            let consumed = build_consumed(&v.input);
            observation_digest(&consumed)
                .unwrap_or_else(|e| panic!("{}: observation_digest failed: {e}", v.name))
        } else if map_get(&v.input, "object").is_some() {
            let obj = build_materialized_object_from_fixture(map_get(&v.input, "object").unwrap());
            materialized_object_digest(&obj)
                .unwrap_or_else(|e| panic!("{}: materialized_object_digest failed: {e}", v.name))
        } else {
            panic!(
                "{}: input.json has neither \"plan\" nor \"consumed\" nor \"object\"",
                v.name
            );
        };

        if got_digest != want_digest {
            failures.push(format!("{}: got {got_digest}, want {want_digest}", v.name));
        }
    }

    assert!(
        failures.is_empty(),
        "{} of {} digest vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

/// `conformance/differential/materialized/` -- `MaterializedObject::
/// try_new`/`go/materialized`'s `NewMaterializedObject`: the
/// Complete-property custody-boundary check named by #39, built by #40,
/// and ported to Go by #45. Given a candidate's own key set and the key
/// set the environment claims the schema declares, both languages must
/// agree on accept/reject.
///
/// Field VALUES don't matter for this check -- `try_new`'s own key-set
/// comparison never inspects them -- so every field here is wrapped as a
/// trivial `Intent(Authored(Some(Bool(true))))`; only the key NAMES are
/// actually exercised. This is deliberately narrower than F6-F9's own
/// differential groups: Rust's closed enums make an invalid
/// `FieldEvidence`/`IntentEvidence` unconstructable in the first place
/// (unlike Go, which needs its own `Valid()`/`canonical.IsValue` checks,
/// already covered by `go/materialized`'s own unit tests, not eligible
/// for a cross-language vector since there is no Rust side of that
/// comparison to run), so the one piece of logic genuinely shared and
/// genuinely at risk of diverging is the key-set comparison itself.
#[test]
fn materialized_vectors() {
    let vectors = load_vectors("materialized");
    assert!(
        !vectors.is_empty(),
        "differential/materialized has no vectors -- an empty corpus trivially passes"
    );

    let mut failures = Vec::new();
    for v in &vectors {
        let field_keys = str_seq_field(&v.input, "fields");
        let expected_keys: BTreeSet<String> = str_seq_field(&v.input, "expected_keys")
            .into_iter()
            .collect();

        let mut fields = BTreeMap::new();
        for k in &field_keys {
            fields.insert(
                k.clone(),
                MaterializedField {
                    capability: Capability::Implemented,
                    evidence: FieldEvidence::Intent(IntentEvidence::Authored(Some(Value::Bool(
                        true,
                    )))),
                },
            );
        }

        let got_accepted = MaterializedObject::try_new(fields, &expected_keys).is_ok();
        let want_accepted = bool_field(&v.expected, "accepted");
        if got_accepted != want_accepted {
            failures.push(format!(
                "{}: accepted: got {got_accepted}, want {want_accepted}",
                v.name
            ));
        }
    }

    assert!(
        failures.is_empty(),
        "{} of {} materialized vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

// ---------------------------------------------------------------------------
// conformance/differential/verdict/ -- the assembled verdict artifact
// (`docs/VERDICT-SCHEMA.md`). Every vector runs `evaluate` on the same input
// the `plan` group uses, builds the five-field artifact, and compares its
// canonical bytes with the pinned ones. The Go peer (`go/verdict`) reads the
// identical files and must produce the identical bytes.
// ---------------------------------------------------------------------------

fn parse_object(s: &str) -> ObjectConformance {
    match s {
        "CONFORMANT" => ObjectConformance::Conformant,
        "DRIFT" => ObjectConformance::Drift,
        "INCOMPLETE" => ObjectConformance::Incomplete,
        other => panic!("unknown object verdict {other:?}"),
    }
}

/// A vector's optional `tamper` list edits the `evaluate` result before the
/// artifact is built, to reach states a real `evaluate` never produces.
fn apply_tamper(result: &mut ObjectVerdict, input: &Value) {
    let Some(Value::Seq(ops)) = map_get(input, "tamper") else {
        return;
    };
    for op in ops {
        match str_field(op, "op") {
            "drop_consumed" => {
                result.consumed.remove(str_field(op, "path"));
            }
            "add_consumed" => {
                result
                    .consumed
                    .insert(str_field(op, "path").to_string(), ConsumedField::Absent);
            }
            "drop_field" => {
                result.fields.remove(str_field(op, "path"));
            }
            "set_object" => result.object = parse_object(str_field(op, "value")),
            other => panic!("unknown tamper op {other:?}"),
        }
    }
}

fn evaluate_vector(v: &Vector) -> (ConformancePlan, ObjectVerdict) {
    let intent = map_get(&v.input, "intent").unwrap_or(&Value::Null);
    let observed = map_get(&v.input, "observed").unwrap_or(&Value::Null);
    let obs = build_observation(&v.input);
    let plan = build_plan(&v.input);
    let mut result = evaluate(
        &intent_object(intent),
        &observed_object(observed, &obs),
        &obs,
        &plan,
    );
    apply_tamper(&mut result, &v.input);
    (plan, result)
}

/// Empty means the artifact matches the pinned expectation exactly: the
/// canonical bytes equal the pinned string, and the pinned `verdict` tree
/// canonicalizes to those same bytes.
fn verdict_mismatches(got: &ConformanceVerdict, expected: &Value) -> Vec<String> {
    let mut out = Vec::new();
    let bytes = verdict_canonical_bytes(got).expect("a verdict canonicalizes");
    let want = str_field(expected, "canonical");
    if bytes != want.as_bytes() {
        out.push(format!(
            "canonical bytes differ\n    got:  {}\n    want: {want}",
            String::from_utf8_lossy(&bytes)
        ));
    }
    let tree = map_get(expected, "verdict").expect("expected holds a verdict tree");
    let tree_bytes = to_canonical_json(tree).expect("pinned tree canonicalizes");
    if tree_bytes != bytes {
        out.push(
            "pinned verdict tree and pinned canonical string disagree with the artifact"
                .to_string(),
        );
    }
    out
}

#[test]
fn verdict_vectors() {
    let vectors = load_vectors("verdict");
    assert!(
        !vectors.is_empty(),
        "differential/verdict has no vectors -- an empty corpus trivially passes"
    );
    let plan_vectors = load_vectors("plan");

    let mut failures = Vec::new();
    let mut successes = 0;
    let mut refusals = 0;
    for v in &vectors {
        let (plan, result) = evaluate_vector(v);
        let built = build_verdict(&plan, &result);

        if let Some(Value::Map(_)) = map_get(&v.expected, "error") {
            refusals += 1;
            let want = map_get(&v.expected, "error").expect("checked");
            match built {
                Ok(_) => failures.push(format!("{}: expected a refusal, got an artifact", v.name)),
                Err(e) => {
                    if e.code != str_field(want, "code") || e.path != str_field(want, "path") {
                        failures.push(format!(
                            "{}: refusal got {} at {}, want {} at {}",
                            v.name,
                            e.code,
                            e.path,
                            str_field(want, "code"),
                            str_field(want, "path")
                        ));
                    }
                }
            }
            continue;
        }

        successes += 1;
        let got = match built {
            Ok(g) => g,
            Err(e) => {
                failures.push(format!("{}: unexpected refusal: {e}", v.name));
                continue;
            }
        };
        for m in verdict_mismatches(&got, &v.expected) {
            failures.push(format!("{}: {m}", v.name));
        }
        // The artifact's `object`/`fields` are the plan group's own pinned
        // expectation for the same input, not a second opinion.
        if let Some(pv) = plan_vectors.iter().find(|p| p.name == v.name) {
            let got_fields: BTreeMap<String, String> = got
                .fields
                .iter()
                .map(|(k, fv)| (k.clone(), fv.as_str().to_string()))
                .collect();
            if got.object.as_str() != str_field(&pv.expected, "object")
                || got_fields != fields_from_value(&pv.expected)
            {
                failures.push(format!(
                    "{}: object/fields differ from the plan group's pin",
                    v.name
                ));
            }
        }
    }

    assert!(
        successes > 0 && refusals > 0,
        "the corpus needs both artifacts and refusals"
    );
    assert!(
        failures.is_empty(),
        "{} of {} verdict vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

/// The corpus must be able to fail: each deliberate divergence of an
/// otherwise correct artifact has to be caught by the very comparison the
/// vectors use. The Go peer runs the identical list of divergences.
#[test]
fn verdict_vectors_detect_deliberate_divergence() {
    type Mutation = (&'static str, fn(&mut ConformanceVerdict));
    fn flip_hex(d: &str) -> String {
        let mut chars: Vec<char> = d.chars().collect();
        let last = chars.len() - 1;
        chars[last] = if chars[last] == '0' { '1' } else { '0' };
        chars.into_iter().collect()
    }
    let mutations: [Mutation; 8] = [
        ("schema version bumped", |v| v.verdict_schema_version += 1),
        ("object changed", |v| {
            v.object = if v.object == ObjectConformance::Conformant {
                ObjectConformance::Drift
            } else {
                ObjectConformance::Conformant
            }
        }),
        ("one field verdict changed", |v| {
            let key = v
                .fields
                .keys()
                .next()
                .expect("a vector has a field")
                .clone();
            let cur = v.fields[&key];
            v.fields.insert(
                key,
                if cur == FieldVerdict::Drift {
                    FieldVerdict::Conformant
                } else {
                    FieldVerdict::Drift
                },
            );
        }),
        ("one field dropped", |v| {
            let key = v
                .fields
                .keys()
                .next()
                .expect("a vector has a field")
                .clone();
            v.fields.remove(&key);
        }),
        ("one field added", |v| {
            v.fields
                .insert("/extra".to_string(), FieldVerdict::Conformant);
        }),
        ("plan digest altered", |v| {
            v.conformance_plan_digest = flip_hex(&v.conformance_plan_digest)
        }),
        ("observation digest altered", |v| {
            v.observation_digest = flip_hex(&v.observation_digest)
        }),
        ("plan and observation digests swapped", |v| {
            std::mem::swap(&mut v.conformance_plan_digest, &mut v.observation_digest)
        }),
    ];

    let mut checked = 0;
    for v in load_vectors("verdict") {
        if map_get(&v.expected, "canonical").is_none() {
            continue;
        }
        let (plan, result) = evaluate_vector(&v);
        let good = build_verdict(&plan, &result).expect("a success vector builds");
        assert!(
            verdict_mismatches(&good, &v.expected).is_empty(),
            "{}: the unmodified artifact must match first",
            v.name
        );
        for (what, mutate) in &mutations {
            let mut bad = good.clone();
            mutate(&mut bad);
            assert!(
                !verdict_mismatches(&bad, &v.expected).is_empty(),
                "{}: divergence not detected: {what}",
                v.name
            );
            checked += 1;
        }
    }
    assert!(checked > 0, "no success vector was mutated");
}

/// The primary entry point must give the pinned bytes too: every artifact
/// vector (the corpus is unchanged), evaluated and assembled in one
/// operation, matches the same pin the low-level builder is held to.
#[test]
fn verdict_vectors_through_the_entry_point() {
    let mut checked = 0;
    for v in load_vectors("verdict") {
        if map_get(&v.expected, "canonical").is_none() {
            continue;
        }
        let intent = map_get(&v.input, "intent").unwrap_or(&Value::Null);
        let observed = map_get(&v.input, "observed").unwrap_or(&Value::Null);
        let obs = build_observation(&v.input);
        let plan = build_plan(&v.input);
        let got = evaluate_verdict(
            &intent_object(intent),
            &observed_object(observed, &obs),
            &obs,
            &plan,
        )
        .unwrap_or_else(|e| panic!("{}: {e}", v.name));
        let mismatches = verdict_mismatches(&got, &v.expected);
        assert!(mismatches.is_empty(), "{}: {mismatches:?}", v.name);
        checked += 1;
    }
    assert!(checked > 0, "no artifact vector was checked");
}

// ---------------------------------------------------------------------------
// conformance/differential/receipt/ -- the receipt verifier
// (`docs/RECEIPT-VERIFIER.md`). Each vector holds a receipt document, the
// authored input, a materialized object and, optionally, an explicit path
// binding. Both languages must accept or reject identically and, on
// rejection, name the same code, rule and location.
// ---------------------------------------------------------------------------

/// `Ok(())` for an accepted vector, else the rejection's `(code, rule, path)`.
fn run_receipt_vector(input: &Value) -> std::result::Result<(), (String, String, String)> {
    let object = build_materialized_object_from_fixture(map_get(input, "object").unwrap());
    let authored = map_get(input, "authored_input").unwrap();
    let mut binding = PathBinding::new();
    if let Some(Value::Map(m)) = map_get(input, "path_binding") {
        for (k, v) in m.iter() {
            let Value::Str(key) = v else {
                panic!("path_binding values are strings")
            };
            binding.insert(k.to_string(), key.clone());
        }
    }
    let triple = |e: cic_primitive_engine::Error| (e.code.to_string(), e.rule.to_string(), e.path);
    let receipt = Receipt::from_value(map_get(input, "receipt").unwrap()).map_err(triple)?;
    verify_receipt(&receipt, &object, authored, &binding).map_err(triple)
}

#[test]
fn receipt_vectors() {
    let vectors = load_vectors("receipt");
    assert!(
        !vectors.is_empty(),
        "differential/receipt has no vectors -- an empty corpus trivially passes"
    );
    let mut failures = Vec::new();
    let (mut accepted, mut rejected) = (0, 0);
    for v in &vectors {
        let got = run_receipt_vector(&v.input);
        if bool_field(&v.expected, "accepted") {
            accepted += 1;
            if let Err(e) = got {
                failures.push(format!("{}: want accepted, got {e:?}", v.name));
            }
        } else {
            rejected += 1;
            let want = map_get(&v.expected, "error").expect("a rejection vector names its error");
            let want = (
                str_field(want, "code").to_string(),
                str_field(want, "rule").to_string(),
                str_field(want, "path").to_string(),
            );
            match got {
                Ok(()) => {
                    failures.push(format!("{}: want rejection {want:?}, got accepted", v.name))
                }
                Err(e) if e != want => {
                    failures.push(format!("{}: want {want:?}, got {e:?}", v.name));
                }
                Err(_) => {}
            }
        }
    }
    assert!(
        accepted >= 3 && rejected >= 20,
        "corpus too thin: {accepted} accepted, {rejected} rejected"
    );
    assert!(
        failures.is_empty(),
        "{} of {} receipt vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

/// The harness must be able to fail: every accepted vector, with one field
/// of its receipt altered, must turn into the rejection that alteration
/// deserves.
#[test]
fn receipt_vectors_detect_deliberate_divergence() {
    fn flip_hex(d: &str) -> String {
        let mut chars: Vec<char> = d.chars().collect();
        let last = chars.len() - 1;
        chars[last] = if chars[last] == '0' { '1' } else { '0' };
        chars.into_iter().collect()
    }
    type Mutation = (
        &'static str,
        &'static str,
        fn(&mut cic_primitive_engine::reader::Map),
    );
    let mutations: [Mutation; 4] = [
        ("input digest altered", "E_RECEIPT_MISMATCH", |m| {
            let Some(Value::Str(d)) = m.get("input_digest") else {
                panic!()
            };
            let d = flip_hex(d);
            m.insert("input_digest", Value::Str(d));
        }),
        ("output digest altered", "E_RECEIPT_MISMATCH", |m| {
            let Some(Value::Str(d)) = m.get("output_digest") else {
                panic!()
            };
            let d = flip_hex(d);
            m.insert("output_digest", Value::Str(d));
        }),
        ("version altered", "E_INVALID_RECEIPT", |m| {
            m.insert("receipt_schema_version", Value::Int(2));
        }),
        ("field retyped", "E_INVALID_RECEIPT", |m| {
            m.insert("engine_version", Value::Int(1));
        }),
    ];

    let mut checked = 0;
    for v in load_vectors("receipt") {
        if !bool_field(&v.expected, "accepted") {
            continue;
        }
        assert!(run_receipt_vector(&v.input).is_ok(), "{}: baseline", v.name);
        for (what, want_code, mutate) in &mutations {
            let mut input = v.input.clone();
            let Value::Map(top) = &mut input else {
                panic!()
            };
            let Some(Value::Map(doc)) = top.get_mut("receipt") else {
                panic!()
            };
            let Some(Value::Map(body)) = doc.get_mut("materialization") else {
                panic!()
            };
            mutate(body);
            match run_receipt_vector(&input) {
                Err((code, _, _)) if code == *want_code => checked += 1,
                other => panic!("{}: {what}: expected {want_code}, got {other:?}", v.name),
            }
        }
    }
    assert!(checked >= 12, "too few mutations were exercised: {checked}");
}

// ---------------------------------------------------------------------------
// `conformance/differential/schema_identity/` -- the D1.3 schema identity
// contract (`docs/RECEIPT-SCHEMA.md`, "Schema identity contract"). Each vector
// holds the real bytes of a schema source file next to its input.json; the Go
// peer (go/schemaidentity) reads the identical files.
// ---------------------------------------------------------------------------

fn opt_str(v: &Value, key: &str) -> Option<String> {
    match map_get(v, key) {
        Some(Value::Str(s)) => Some(s.clone()),
        Some(Value::Null) | None => None,
        _ => panic!("expected string or null field {key:?}"),
    }
}

/// `Ok((schema_name, schema_digest))` for an accepted vector, else the rejection's `(code, rule, path)`.
fn run_schema_identity_vector(
    name: &str,
    input: &Value,
) -> std::result::Result<(String, String), (String, String, String)> {
    let source = fs::read(
        corpus_root()
            .join("schema_identity")
            .join(name)
            .join(str_field(input, "source")),
    )
    .unwrap_or_else(|e| panic!("{name}: source: {e}"));
    let claimed = opt_str(input, "claimed_digest");
    let namespace = opt_str(input, "namespace");
    let kind = opt_str(input, "kind");
    bind_schema_identity(
        &source,
        claimed.as_deref(),
        namespace.as_deref(),
        kind.as_deref(),
    )
    .map(|id| (id.schema_name, id.schema_digest))
    .map_err(|e| (e.code.to_string(), e.rule.to_string(), e.path))
}

#[test]
fn schema_identity_vectors() {
    let vectors = load_vectors("schema_identity");
    assert!(
        !vectors.is_empty(),
        "differential/schema_identity has no vectors -- an empty corpus trivially passes"
    );
    let mut failures = Vec::new();
    let (mut accepted, mut rejected) = (0, 0);
    for v in &vectors {
        let got = run_schema_identity_vector(&v.name, &v.input);
        if bool_field(&v.expected, "accepted") {
            accepted += 1;
            let want = (
                str_field(&v.expected, "schema_name").to_string(),
                str_field(&v.expected, "schema_digest").to_string(),
            );
            if got != Ok(want.clone()) {
                failures.push(format!("{}: want {want:?}, got {got:?}", v.name));
            }
        } else {
            rejected += 1;
            let want = map_get(&v.expected, "error").expect("a rejection vector names its error");
            let want = (
                str_field(want, "code").to_string(),
                str_field(want, "rule").to_string(),
                str_field(want, "path").to_string(),
            );
            if got != Err(want.clone()) {
                failures.push(format!("{}: want rejection {want:?}, got {got:?}", v.name));
            }
        }
    }
    assert!(
        accepted >= 5 && rejected >= 18,
        "corpus too thin: {accepted} accepted, {rejected} rejected"
    );
    assert!(
        failures.is_empty(),
        "{} of {} schema identity vectors failed:\n  {}",
        failures.len(),
        vectors.len(),
        failures.join("\n  ")
    );
}

/// The vectors marked `identity_from_source` state the namespace and the kind that the file itself declares under `spec.identity`; this
/// reads the file with the engine's own reader and checks they agree, so the corpus cannot drift from the bytes it hashes. (The Go peer has
/// no YAML reader; it checks the digests and the name composition on the same files.)
#[test]
fn schema_identity_vectors_state_what_their_source_declares() {
    let mut checked = 0;
    for v in load_vectors("schema_identity") {
        if !matches!(
            map_get(&v.input, "identity_from_source"),
            Some(Value::Bool(true))
        ) {
            continue;
        }
        let bytes = fs::read(
            corpus_root()
                .join("schema_identity")
                .join(&v.name)
                .join(str_field(&v.input, "source")),
        )
        .unwrap();
        let doc = reader::parse(&bytes, Stage::Read, "$", "schema.yaml").unwrap();
        let identity = map_get(map_get(&doc, "spec").unwrap(), "identity").unwrap();
        assert_eq!(
            str_field(identity, "namespace"),
            str_field(&v.input, "namespace"),
            "{}",
            v.name
        );
        assert_eq!(
            str_field(identity, "kind"),
            str_field(&v.input, "kind"),
            "{}",
            v.name
        );
        checked += 1;
    }
    assert!(checked >= 2, "too few source-declared vectors: {checked}");
}

/// The harness must be able to fail: the golden source with a different byte, or with the final LF removed, must stop matching the golden
/// digest, and the digest function must not be insensitive to any one byte.
#[test]
fn schema_identity_vectors_detect_deliberate_divergence() {
    let dir = corpus_root()
        .join("schema_identity")
        .join("golden_with_final_lf");
    let source = fs::read(dir.join("schema.yaml")).unwrap();
    assert_eq!(source.len(), 314);
    let golden = schema_digest(&source);
    let mut checked = 0;
    for i in 0..source.len() {
        let mut altered = source.clone();
        altered[i] ^= 1;
        assert_ne!(schema_digest(&altered), golden, "byte {i}");
        let e = bind_schema_identity(&altered, Some(&golden), Some("cic:storage"), Some("K"))
            .unwrap_err();
        assert_eq!(e.rule, "R-SCHEMA-DIGEST-MISMATCH", "byte {i}");
        checked += 1;
    }
    assert_eq!(checked, 314);
    assert_ne!(schema_digest(&source[..313]), golden);
}

/// What the library's panic on a plan that is not well formed starts with (`engine/src/plan.rs`, `validate`).
const PLAN_PANIC_PREFIX: &str = "plan: ";

fn panic_text(payload: &(dyn std::any::Any + Send)) -> String {
    payload
        .downcast_ref::<String>()
        .cloned()
        .or_else(|| payload.downcast_ref::<&str>().map(|s| (*s).to_string()))
        .unwrap_or_default()
}

/// Whether a panic is the library's way of saying a plan is not well formed.
fn is_plan_refusal(payload: &(dyn std::any::Any + Send)) -> bool {
    panic_text(payload).starts_with(PLAN_PANIC_PREFIX)
}

/// The harness takes a panic for E_PLAN_INVALID only when the library says it is a plan that is not well formed. A panic from
/// a string cut inside a character (the defect the r5 review found in the selector check) is not one.
#[test]
fn a_panic_that_is_no_plan_refusal_is_not_taken_for_one() {
    let cut = std::panic::catch_unwind(|| {
        let seg = std::hint::black_box("{\u{e9}");
        let _ = &seg[1..seg.len() - 1];
    })
    .expect_err("a cut inside a character panics");
    assert!(
        !is_plan_refusal(cut.as_ref()),
        "{}",
        panic_text(cut.as_ref())
    );
    let bad_plan = std::panic::catch_unwind(|| panic!("plan: a planned path lies inside another"))
        .expect_err("panics");
    assert!(is_plan_refusal(bad_plan.as_ref()));
    let silent = std::panic::catch_unwind(|| std::panic::panic_any(7_u8)).expect_err("panics");
    assert!(!is_plan_refusal(silent.as_ref()));
}

/// The protocol 1 cases of `fixtures/lists/vectors.json` (hand-written outcomes) through the library. The observed key of a
/// planned list stays readable whatever its coverage says, as at the Go command boundary.
#[test]
fn list_vectors_protocol_1() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/lists/vectors.json"
    );
    let bytes = fs::read(path).expect("vectors");
    let doc = reader::parse(&bytes, Stage::Read, "$", "vectors.json").expect("vectors parse");
    let Some(Value::Seq(cases)) = map_get(&doc, "cases") else {
        panic!("cases");
    };
    let mut run = 0;
    for case in cases {
        let name = str_field(case, "name");
        let request = reader::parse(
            str_field(case, "request").as_bytes(),
            Stage::Read,
            "$",
            name,
        );
        let numeric = name.starts_with("v1-number-");
        // a request the reader refuses is an underflow (the reader is where it is refused) or a surrogate case (protocol 2)
        let Ok(request) = request else {
            if numeric {
                assert_eq!(
                    str_field(map_get(case, "expect").expect("expect"), "code"),
                    "E_REQUEST_INVALID",
                    "{name}"
                );
                assert!(name.contains("underflow"), "{name}: not read");
            }
            continue;
        };
        if !matches!(map_get(&request, "protocol"), Some(Value::Int(1))) {
            continue;
        }
        let expect = map_get(case, "expect").expect("expect");
        // refusals of the request document belong to a command (protocol 1 has one in Go only); a number is refused by the
        // library too
        if let (false, Value::Map(m)) = (numeric, expect) {
            if matches!(m.get("code"), Some(Value::Str(c)) if c == "E_REQUEST_INVALID")
                && !name.starts_with("v1-selector-")
            {
                continue;
            }
        }
        run += 1;
        // what the Go command does around the library: protocol 1 has no Rust command
        let obs = build_observation(&request)
            .renamed(|p| p.strip_prefix('/').unwrap_or(p).replace("}//", "}/"))
            .expect("the vectors name a path once");
        let plan = map_get(&request, "plan").expect("plan");
        let paths = |member: &str| -> Vec<String> {
            let Some(Value::Seq(items)) = map_get(plan, member) else {
                panic!("{member}");
            };
            items
                .iter()
                .map(|i| str_field(i, "path").trim_matches('/').to_string())
                .collect()
        };
        let readable: Vec<String> = paths("collections")
            .into_iter()
            .chain(paths("scalars").into_iter().filter(|p| p.contains('/')))
            .map(|p| p.split('/').next().unwrap_or_default().to_string())
            .collect();
        let state = map_get(&request, "observed").expect("observed");
        let absent_but_there = paths("scalars").iter().any(|p| {
            !p.contains('/') && map_get(state, p).is_some() && obs.coverage(p) == Coverage::Absent
        });
        let outcome = std::panic::catch_unwind(|| {
            let intent = intent_object(map_get(&request, "intent").expect("intent"));
            let observed = object_from_value(state, |k, val| {
                let coverage = if readable.iter().any(|r| r == k) {
                    Coverage::Observed
                } else {
                    obs.coverage(k)
                };
                FieldEvidence::Observation(match coverage {
                    Coverage::Observed => ConsumedField::Observed(val),
                    Coverage::Absent => ConsumedField::Absent,
                    Coverage::Unobserved => ConsumedField::Unobserved,
                    Coverage::Unknown => ConsumedField::Unknown,
                })
            });
            evaluate_checked(&intent, &observed, &obs, &build_plan(&request))
        });
        // the command looks at the wire only for a plan that is accepted
        if absent_but_there
            && !matches!(map_get(expect, "code"), Some(Value::Str(c)) if c == "E_PLAN_INVALID")
        {
            assert_eq!(
                str_field(expect, "code"),
                "E_COVERAGE_CONTRADICTION",
                "{name}"
            );
            continue;
        }
        match (outcome, map_get(expect, "code")) {
            // only a plan the library names as not planned (a panic that says so) stands for E_PLAN_INVALID; any other panic is
            // a defect of the library or of this harness, never a refusal
            (Err(payload), Some(Value::Str(code))) => {
                assert!(
                    is_plan_refusal(payload.as_ref()),
                    "{name}: the library panicked on a well-formed request: {:?}",
                    panic_text(payload.as_ref())
                );
                assert_eq!(code, "E_PLAN_INVALID", "{name}");
            }
            (Err(payload), None) => {
                panic!("{name}: the library panicked, the vector expects a verdict: {payload:?}")
            }
            (Ok(Err(r)), Some(Value::Str(code))) => assert_eq!(r.code, code, "{name}"),
            (Ok(Ok(v)), None) => {
                assert_eq!(v.object.as_str(), str_field(expect, "object"), "{name}");
                let got: BTreeMap<String, String> = v
                    .fields
                    .iter()
                    .map(|(k, f)| (k.clone(), f.as_str().to_string()))
                    .collect();
                assert_eq!(got, fields_from_value(expect), "{name}");
            }
            _ => panic!("{name}: the outcome and the expectation differ in kind"),
        }
    }
    assert!(run >= 15, "only {run} protocol 1 cases ran");
}
