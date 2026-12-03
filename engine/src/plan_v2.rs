//! Protocol 2 evaluation: the same classification as [`crate::plan::evaluate`] ([`classify_field_value`], the same consumed-evidence
//! rule), but over paths in the ADR 0006 grammar (`cic-path/1`) and with the elements of a keyed list found by the typed, injective
//! identity of [`crate::elemid`] (`cic-elemid/1`). Only how a path is read and how an element is found differ; nothing of the
//! comparison or of the coverage rules is reimplemented. The Rust peer of `go/plan/plan_v2.go`; the legacy `evaluate` is untouched.

use crate::conformance::{classify_field_value, CompareType, Coverage, FieldVerdict, Observation};
use crate::elemid::{identities, KeySpec, Profile};
use crate::materialized::{FieldEvidence, MaterializedObject};
use crate::pathtext::{self, Seg};
use crate::plan::{aggregate, ConsumedField, FieldPlan, ObjectVerdict};
use crate::reader::Value;
use std::collections::{BTreeMap, BTreeSet};

/// The path grammar of protocol 2.
pub const PATH_SCHEME: &str = "cic-path/1";

/// The refusal code of a malformed plan.
pub const PLAN_INVALID: &str = "E_PLAN_INVALID";

/// A keyed list of the plan: its path (field segments only), its typed key declaration in the schema's order, and the per-element
/// field plans (paths of fields relative to the element, written `$.name`).
#[derive(Debug, Clone)]
pub struct CollectionPlanV2 {
    /// The path of the list (`$.tags`).
    pub path: String,
    /// The typed key declaration, in the schema's order.
    pub keys: Vec<KeySpec>,
    /// The element field plans.
    pub elements: Vec<FieldPlan>,
}

/// The protocol 2 plan.
#[derive(Debug, Clone, Default)]
pub struct ConformancePlanV2 {
    /// The scalar field plans (`$.name`).
    pub scalars: Vec<FieldPlan>,
    /// The keyed lists.
    pub collections: Vec<CollectionPlanV2>,
}

/// A refused plan or request: the code and where the fault is (`intent`, `observed`, or empty for the plan).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Refusal {
    /// The refusal code.
    pub code: &'static str,
    /// `intent`, `observed`, or empty.
    pub side: &'static str,
}

/// The names of a path of field segments only, or `None`.
fn field_names(path: &str) -> Option<Vec<String>> {
    let segs = pathtext::parse(path).ok()?;
    if segs.is_empty() {
        return None;
    }
    segs.into_iter()
        .map(|s| match s {
            Seg::Field(f) => Some(f),
            Seg::Item(_) => None,
        })
        .collect()
}

impl ConformancePlanV2 {
    /// Checks the plan without panicking: strict canonical field paths, no repeated path, a key for every collection.
    ///
    /// # Errors
    /// [`PLAN_INVALID`].
    pub fn validate(&self) -> Result<(), Refusal> {
        let bad = Refusal {
            code: PLAN_INVALID,
            side: "",
        };
        let mut seen = BTreeSet::new();
        for fp in &self.scalars {
            if field_names(&fp.path).is_none() || !seen.insert(fp.path.clone()) {
                return Err(bad);
            }
        }
        for c in &self.collections {
            if field_names(&c.path).is_none() || !seen.insert(c.path.clone()) || c.keys.is_empty() {
                return Err(bad);
            }
            let mut inner = BTreeSet::new();
            for ef in &c.elements {
                if field_names(&ef.path).is_none() || !inner.insert(ef.path.clone()) {
                    return Err(bad);
                }
            }
        }
        Ok(())
    }
}

/// Follows field names through nested objects.
fn walk<'a>(mut v: &'a Value, names: &[String]) -> Option<&'a Value> {
    for n in names {
        let Value::Map(m) = v else { return None };
        v = m.get(n)?;
    }
    Some(v)
}

/// Resolves a field path against a materialized object: the first name is the object key.
fn resolve<'a>(root: &'a MaterializedObject, names: &[String]) -> Option<&'a Value> {
    let v = root.get(&names[0])?.value()?;
    walk(v, &names[1..])
}

/// `scalar_coverage` for a protocol 2 path: for a single-name path the observed root's own evidence is authoritative when it
/// carries a coverage, the observation list is the fallback.
fn scalar_coverage(
    observed: &MaterializedObject,
    path: &str,
    names: &[String],
    obs: &Observation,
) -> Coverage {
    if names.len() == 1 {
        if let Some(FieldEvidence::Observation(cf) | FieldEvidence::DerivedObservation(cf)) =
            observed.get(&names[0]).map(|f| &f.evidence)
        {
            return cf.coverage();
        }
    }
    obs.coverage(path)
}

/// The elements of a keyed list: none when the list is absent or not a list.
fn elements_of<'a>(root: &'a MaterializedObject, names: &[String]) -> &'a [Value] {
    match resolve(root, names) {
        Some(Value::Seq(l)) => l,
        _ => &[],
    }
}

/// The canonical path of an element field: the list path, the identity selector, the element field names.
fn element_path(coll_path: &str, identity: &str, element_field: &str) -> Option<String> {
    let mut segs = pathtext::parse(&format!("{coll_path}{identity}")).ok()?;
    for n in field_names(element_field)? {
        segs.push(Seg::Field(n));
    }
    pathtext::format(&segs).ok()
}

/// Records one classified path.
fn classify(
    fields: &mut BTreeMap<String, FieldVerdict>,
    consumed: &mut BTreeMap<String, ConsumedField>,
    path: &str,
    coverage: Coverage,
    iv: Option<&Value>,
    ov: Option<&Value>,
    compare: CompareType,
) {
    fields.insert(
        path.to_string(),
        classify_field_value(
            coverage,
            iv.is_some(),
            iv.unwrap_or(&Value::Null),
            ov.unwrap_or(&Value::Null),
            compare,
        ),
    );
    consumed.insert(
        path.to_string(),
        ConsumedField::from_coverage(coverage, ov.unwrap_or(&Value::Null)),
    );
}

/// The object verdict under the protocol 2 plan. The identities of the intent list and of the observed list are checked
/// SEPARATELY and BEFORE any comparison (a duplicate, a missing or null key, a wrong key type, a value outside the profile refuse
/// the whole request); the elements then correspond by the byte equality of their identity text.
///
/// # Errors
/// A [`Refusal`] with the code of the lowest check phase present and the side.
pub fn evaluate_v2(
    intent: &MaterializedObject,
    observed: &MaterializedObject,
    obs: &Observation,
    plan: &ConformancePlanV2,
    profile: Profile,
) -> Result<ObjectVerdict, Refusal> {
    plan.validate()?;
    let mut fields = BTreeMap::new();
    let mut consumed = BTreeMap::new();
    for fp in &plan.scalars {
        let names = field_names(&fp.path).ok_or(Refusal {
            code: PLAN_INVALID,
            side: "",
        })?;
        let coverage = scalar_coverage(observed, &fp.path, &names, obs);
        classify(
            &mut fields,
            &mut consumed,
            &fp.path,
            coverage,
            resolve(intent, &names),
            resolve(observed, &names),
            fp.compare,
        );
    }
    for c in &plan.collections {
        let names = field_names(&c.path).ok_or(Refusal {
            code: PLAN_INVALID,
            side: "",
        })?;
        let mut sides: Vec<BTreeMap<String, &Value>> = Vec::new();
        for (side, root) in [("intent", intent), ("observed", observed)] {
            let list = elements_of(root, &names);
            let ids = identities(&c.keys, list, profile).map_err(|code| Refusal { code, side })?;
            sides.push(ids.into_iter().zip(list.iter()).collect());
        }
        let all: BTreeSet<&String> = sides.iter().flat_map(BTreeMap::keys).collect();
        for id in all {
            for ef in &c.elements {
                let path = element_path(&c.path, id, &ef.path).ok_or(Refusal {
                    code: PLAN_INVALID,
                    side: "",
                })?;
                let enames = field_names(&ef.path).ok_or(Refusal {
                    code: PLAN_INVALID,
                    side: "",
                })?;
                let iv = sides[0].get(id).and_then(|e| walk(e, &enames));
                let ov = sides[1].get(id).and_then(|e| walk(e, &enames));
                classify(
                    &mut fields,
                    &mut consumed,
                    &path,
                    obs.coverage(&path),
                    iv,
                    ov,
                    ef.compare,
                );
            }
        }
    }
    Ok(ObjectVerdict {
        object: aggregate(&fields),
        fields,
        consumed,
    })
}
