//! `cic-primitive eval`: protocol 2 of the evaluator process, the Rust peer of the Go `cic-primitive-eval` (docs/EVAL-CLI.md).
//!
//! An ADAPTER over `cic_primitive_engine::verdict_v2::evaluate_and_build_v2`: it decodes one request from standard input, calls the
//! library and writes one response to standard output. It has no semantics of its own. Protocol 1 (the legacy) is not spoken here:
//! such a request is `E_PROTOCOL`. Exit codes: 0 a verdict, 2 usage or protocol, 3 request rejected, 4 internal.

use cic_primitive_engine::canonical::digest;
use cic_primitive_engine::conformance::{CompareType, Coverage, Observation};
use cic_primitive_engine::elemid::{KeyKind, KeySpec, Profile, POC_LIMIT};
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, IntentEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::plan::{ConsumedField, FieldPlan};
use cic_primitive_engine::plan_v2::{CollectionPlanV2, ConformancePlanV2};
use cic_primitive_engine::reader::{self, Value};
use cic_primitive_engine::verdict_v2::{evaluate_and_build_v2, BuildError, PROFILE_ID_POC};
use cic_primitive_engine::Stage;
use serde::Deserialize;
use serde_json::value::RawValue;
use std::collections::{BTreeMap, BTreeSet};
use std::io::{Read, Write};

/// The request is bounded.
const MAX_REQUEST: usize = 4 << 20;

/// The members of a protocol 2 request, each kept as its raw text where the original token matters.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Request<'a> {
    protocol: i64,
    path_scheme: String,
    identity_scheme: String,
    profile: String,
    #[serde(borrow)]
    intent: &'a RawValue,
    #[serde(borrow)]
    observed: &'a RawValue,
    observation: Vec<ObsEntry>,
    plan: PlanWire,
}

/// One observation entry.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ObsEntry {
    path: String,
    coverage: String,
}

/// A planned field.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct FieldWire {
    path: String,
    compare: String,
}

/// A planned keyed list.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct CollWire {
    path: String,
    keys: Vec<KeyWire>,
    elements: Vec<FieldWire>,
}

/// A key declaration.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct KeyWire {
    name: String,
    #[serde(rename = "type")]
    kind: String,
}

/// The plan of a request.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct PlanWire {
    scalars: Vec<FieldWire>,
    collections: Vec<CollWire>,
}

/// A refusal on its way to the response.
struct Refuse {
    code: String,
    message: String,
    side: &'static str,
    exit: u8,
}

/// An escaped JSON string.
fn jstr(s: &str) -> String {
    serde_json::to_string(s).unwrap_or_else(|_| "\"\"".to_string())
}

/// Whether every number token of a raw JSON text is an integer in its one writing within plus or minus (2^53 - 1): the numeric
/// profile, checked on the original token.
fn profile_ok(raw: &str) -> bool {
    let b = raw.as_bytes();
    let mut i = 0;
    while i < b.len() {
        match b[i] {
            b'"' => {
                i += 1;
                while i < b.len() && b[i] != b'"' {
                    i += if b[i] == b'\\' { 2 } else { 1 };
                }
                i += 1;
            }
            c if c == b'-' || c == b'+' || c.is_ascii_digit() || c == b'.' => {
                let start = i;
                while i < b.len() && matches!(b[i], b'-' | b'+' | b'.' | b'e' | b'E' | b'0'..=b'9')
                {
                    i += 1;
                }
                if !token_ok(&raw[start..i]) {
                    return false;
                }
            }
            _ => i += 1,
        }
    }
    true
}

/// One number token: `0` or `-?[1-9][0-9]*`, magnitude within the profile.
fn token_ok(t: &str) -> bool {
    let digits = t.strip_prefix('-').unwrap_or(t);
    let canonical = t == "0"
        || (digits
            .chars()
            .next()
            .is_some_and(|c| ('1'..='9').contains(&c))
            && digits.chars().all(|c| c.is_ascii_digit()));
    canonical
        && t.parse::<i128>()
            .is_ok_and(|n| n.abs() <= i128::from(POC_LIMIT))
}

/// A fixed-key object from a decoded value.
fn object_of(v: Value) -> Option<BTreeMap<String, Value>> {
    match v {
        Value::Map(m) => Some(m.iter().map(|(k, v)| (k.to_string(), v.clone())).collect()),
        _ => None,
    }
}

/// Wraps the fields of a decoded object into a materialized object whose key set is its own.
fn materialize(
    fields: BTreeMap<String, Value>,
    observed: bool,
    obs: &Observation,
) -> Result<MaterializedObject, String> {
    let mut out = BTreeMap::new();
    let mut keys = BTreeSet::new();
    for (k, v) in fields {
        keys.insert(k.clone());
        let evidence = if observed {
            if matches!(v, Value::Seq(_)) {
                FieldEvidence::Observation(ConsumedField::Observed(v))
            } else {
                let path = format!("$.{k}");
                FieldEvidence::Observation(match obs.coverage(&path) {
                    Coverage::Observed => ConsumedField::Observed(v),
                    Coverage::Absent => ConsumedField::Absent,
                    Coverage::Unobserved => ConsumedField::Unobserved,
                    Coverage::Unknown => ConsumedField::Unknown,
                })
            }
        } else {
            FieldEvidence::Intent(IntentEvidence::Authored(Some(v)))
        };
        out.insert(
            k,
            MaterializedField {
                capability: Capability::Implemented,
                evidence,
            },
        );
    }
    MaterializedObject::try_new(out, &keys).map_err(|e| e.to_string())
}

/// Reads one raw member as a decoded object.
fn decode_object(raw: &RawValue) -> Option<BTreeMap<String, Value>> {
    object_of(reader::parse(raw.get().as_bytes(), Stage::Read, "$", "member").ok()?)
}

/// The compare type named by a request.
fn compare_of(s: &str) -> Option<CompareType> {
    match s {
        "exact" => Some(CompareType::Exact),
        "numeric" => Some(CompareType::Numeric),
        _ => None,
    }
}

/// The coverage named by a request.
fn coverage_of(s: &str) -> Option<Coverage> {
    match s {
        "observed" => Some(Coverage::Observed),
        "absent" => Some(Coverage::Absent),
        "unobserved" => Some(Coverage::Unobserved),
        "unknown" => Some(Coverage::Unknown),
        _ => None,
    }
}

/// Builds the response document of a verdict, or the refusal.
fn evaluate(raw: &str) -> Result<(Vec<u8>, String), Refuse> {
    let bad = |message: String| Refuse {
        code: "E_REQUEST_INVALID".into(),
        message,
        side: "",
        exit: 3,
    };
    // the protocol number first: a request of another protocol is E_PROTOCOL, never decoded as protocol 2 (no fallback to the legacy)
    #[derive(Deserialize)]
    struct Header {
        protocol: Option<i64>,
    }
    if let Ok(h) = serde_json::from_str::<Header>(raw) {
        if h.protocol != Some(2) {
            return Err(Refuse {
                code: "E_PROTOCOL".into(),
                message: "this command speaks protocol 2 only".into(),
                side: "",
                exit: 2,
            });
        }
    }
    let rq: Request = serde_json::from_str(raw).map_err(|e| bad(e.to_string()))?;
    if rq.protocol != 2
        || rq.path_scheme != "cic-path/1"
        || rq.identity_scheme != "cic-elemid/1"
        || rq.profile != PROFILE_ID_POC
    {
        return Err(Refuse { code: "E_PROTOCOL".into(), message: "protocol 2 needs path_scheme cic-path/1, identity_scheme cic-elemid/1 and profile cic-poc-numeric/1".into(), side: "", exit: 2 });
    }
    for (side, member) in [("intent", rq.intent), ("observed", rq.observed)] {
        if !profile_ok(member.get()) {
            return Err(Refuse {
                code: "E_NUMERIC_PROFILE".into(),
                message: format!("a number in the {side} state is outside cic-poc-numeric/1"),
                side,
                exit: 3,
            });
        }
    }
    let mut obs = Observation::new();
    for o in &rq.observation {
        obs.set(
            &o.path,
            coverage_of(&o.coverage)
                .ok_or_else(|| bad(format!("unknown coverage {:?}", o.coverage)))?,
        );
    }
    let field_plan = |f: &FieldWire| {
        compare_of(&f.compare).map(|compare| FieldPlan {
            path: f.path.clone(),
            compare,
        })
    };
    let mut plan = ConformancePlanV2::default();
    for f in &rq.plan.scalars {
        plan.scalars
            .push(field_plan(f).ok_or_else(|| bad("unknown compare type".into()))?);
    }
    for c in &rq.plan.collections {
        let keys = c
            .keys
            .iter()
            .map(|k| KeySpec {
                name: k.name.clone(),
                kind: match k.kind.as_str() {
                    "string" => KeyKind::String,
                    "integer" => KeyKind::Integer,
                    _ => KeyKind::Other,
                },
            })
            .collect();
        let mut elements = Vec::new();
        for e in &c.elements {
            elements.push(field_plan(e).ok_or_else(|| bad("unknown compare type".into()))?);
        }
        plan.collections.push(CollectionPlanV2 {
            path: c.path.clone(),
            keys,
            elements,
        });
    }
    let intent_fields =
        decode_object(rq.intent).ok_or_else(|| bad("intent must be an object".into()))?;
    let observed_fields =
        decode_object(rq.observed).ok_or_else(|| bad("observed must be an object".into()))?;
    let intent = materialize(intent_fields, false, &obs).map_err(bad)?;
    let observed = materialize(observed_fields, true, &obs).map_err(bad)?;
    match evaluate_and_build_v2(&intent, &observed, &obs, &plan, Profile::PoC) {
        Ok(v) => {
            let canon = v.canonical_bytes().map_err(|e| Refuse {
                code: "E_INTERNAL".into(),
                message: e.to_string(),
                side: "",
                exit: 4,
            })?;
            let d = digest(&canon);
            Ok((canon, d))
        }
        Err(BuildError::Refused(r)) => Err(Refuse {
            code: r.code.to_string(),
            message: "the request is refused".into(),
            side: r.side,
            exit: 3,
        }),
        Err(BuildError::Internal(m)) => Err(Refuse {
            code: "E_INTERNAL".into(),
            message: m,
            side: "",
            exit: 4,
        }),
    }
}

/// Reads one request from standard input, writes one response to standard output and returns the exit code.
pub fn run() -> u8 {
    let mut buf = Vec::new();
    if std::io::stdin()
        .take(MAX_REQUEST as u64 + 1)
        .read_to_end(&mut buf)
        .is_err()
    {
        return 4;
    }
    let engine = "{\"name\":\"cic-primitive-eval\",\"version\":\"0.1.0\",\"source\":\"rust\"}";
    let request_digest = digest(&buf);
    let rejected = |code: &str, message: &str| {
        format!("{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"error\":{{\"code\":{},\"message\":{}}}}}\n", jstr(&request_digest), jstr(code), jstr(message))
    };
    let (doc, exit) = if buf.len() > MAX_REQUEST {
        (
            rejected("E_REQUEST_TOO_LARGE", "the request is too large"),
            3,
        )
    } else {
        match std::str::from_utf8(&buf) {
            Err(_) => (rejected("E_REQUEST_INVALID", "the request is not UTF-8"), 3),
            Ok(s) => match evaluate(s) {
                Ok((canon, verdict_digest)) => (
                    format!(
                        "{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"path_scheme\":\"cic-path/1\",\"identity_scheme\":\"cic-elemid/1\",\"profile\":{},\"verdict\":{},\"verdict_digest\":{}}}\n",
                        jstr(&request_digest),
                        jstr(PROFILE_ID_POC),
                        String::from_utf8_lossy(&canon),
                        jstr(&verdict_digest)
                    ),
                    0,
                ),
                Err(r) => {
                    let side = if r.side.is_empty() { String::new() } else { format!(",\"side\":{}", jstr(r.side)) };
                    (
                        format!("{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"error\":{{\"code\":{},\"message\":{}{side}}}}}\n", jstr(&request_digest), jstr(&r.code), jstr(&r.message)),
                        r.exit,
                    )
                }
            },
        }
    };
    if std::io::stdout().write_all(doc.as_bytes()).is_err() {
        return 4;
    }
    exit
}

#[cfg(test)]
mod numeric_profile_tests {
    //! The PoC numeric profile (`cic-poc-numeric/1`) on its normative corpus, `fixtures/numeric-profile/vectors.json`: the original tokens,
    //! each inside every wrapper, whole raw texts, and malformed texts that the check must survive. The Forms library applies the same file.
    use super::profile_ok;
    use std::{sync::mpsc, thread, time::Duration};

    /// `profile_ok` on `text`, with a deadline: a check that does not terminate is a failed assertion here, not a hang that only the
    /// mutation harness's own timeout would notice (a mutant of a loop step makes the scan stand still).
    fn answer(text: &str) -> bool {
        let (tx, rx) = mpsc::channel();
        let owned = text.to_string();
        thread::spawn(move || {
            let _ = tx.send(profile_ok(&owned));
        });
        rx.recv_timeout(Duration::from_secs(5))
            .unwrap_or_else(|_| panic!("profile_ok did not terminate on {text:?}"))
    }

    fn corpus() -> serde_json::Value {
        let raw = std::fs::read_to_string(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../fixtures/numeric-profile/vectors.json"
        ))
        .expect("the numeric profile corpus");
        serde_json::from_str(&raw).expect("json")
    }

    #[test]
    fn every_token_in_every_wrapper() {
        let doc = corpus();
        assert_eq!(doc["contract"], "cic-poc-numeric/1");
        assert_eq!(doc["limit"], 9_007_199_254_740_991_u64);
        let wrappers = doc["wrappers"].as_array().unwrap();
        let tokens = doc["tokens"].as_array().unwrap();
        assert!(
            wrappers.len() >= 4 && tokens.len() >= 30,
            "a thin corpus passes trivially"
        );
        for t in tokens {
            let (id, token) = (t["id"].as_str().unwrap(), t["token"].as_str().unwrap());
            let want = t["expect"] == "accept";
            for w in wrappers {
                let text = w.as_str().unwrap().replace("$T", token);
                assert_eq!(answer(&text), want, "{id}: {token:?} inside {text:?}");
            }
        }
    }

    #[test]
    fn whole_raw_texts() {
        let doc = corpus();
        let raws = doc["raw"].as_array().unwrap();
        assert!(raws.len() >= 15);
        for r in raws {
            let (id, text) = (r["id"].as_str().unwrap(), r["raw"].as_str().unwrap());
            assert_eq!(answer(text), r["expect"] == "accept", "{id}: {text:?}");
        }
    }

    #[test]
    fn a_malformed_text_never_panics() {
        let doc = corpus();
        let cases = doc["no_panic"].as_array().unwrap();
        assert!(cases.len() >= 8);
        for c in cases {
            // only the survival is part of the contract: a panic fails the test, whatever the answer
            let _ = answer(c["raw"].as_str().unwrap());
        }
    }
}
