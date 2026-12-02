//! For a single-name protocol 2 path, the observed root's own evidence is authoritative when it carries a coverage; the observation list is only the
//! fallback (`plan_v2::scalar_coverage`). The same evidence must therefore give the same verdict whatever the list says about the path. Mutation of
//! `scalar_coverage` showed that no test put an evidence and a list that disagree side by side.

use cic_primitive_engine::conformance::{CompareType, Coverage, Observation};
use cic_primitive_engine::elemid::Profile;
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, IntentEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::plan::{ConsumedField, FieldPlan};
use cic_primitive_engine::plan_v2::{evaluate_v2, ConformancePlanV2};
use cic_primitive_engine::reader::Value;
use std::collections::{BTreeMap, BTreeSet};

fn object(evidence: FieldEvidence) -> MaterializedObject {
    let mut fields = BTreeMap::new();
    fields.insert(
        "a".to_string(),
        MaterializedField {
            capability: Capability::Implemented,
            evidence,
        },
    );
    let keys: BTreeSet<String> = ["a".to_string()].into_iter().collect();
    MaterializedObject::try_new(fields, &keys).expect("a one-field object")
}

fn verdict(observed: ConsumedField, listed: Option<Coverage>) -> String {
    let intent = object(FieldEvidence::Intent(IntentEvidence::Authored(Some(
        Value::Str("x".into()),
    ))));
    let observed = object(FieldEvidence::Observation(observed));
    let mut obs = Observation::new();
    if let Some(c) = listed {
        obs.set("$.a", c);
    }
    let plan = ConformancePlanV2 {
        scalars: vec![FieldPlan {
            path: "$.a".into(),
            compare: CompareType::Exact,
        }],
        collections: vec![],
    };
    let v = evaluate_v2(&intent, &observed, &obs, &plan, Profile::PoC).expect("a verdict");
    format!("{:?} {:?}", v.object, v.fields)
}

#[test]
fn the_evidence_of_the_observed_root_wins_over_the_observation_list() {
    // the evidence says observed with the intended value: conformant, whatever the list says
    let observed = || ConsumedField::Observed(Value::Str("x".into()));
    let a = verdict(observed(), Some(Coverage::Observed));
    for listed in [
        None,
        Some(Coverage::Unobserved),
        Some(Coverage::Absent),
        Some(Coverage::Unknown),
    ] {
        assert_eq!(verdict(observed(), listed), a, "the list said {listed:?}");
    }
    // and the evidence is not ignored: when it says unobserved, the list that says observed does not make the field conformant
    let unobserved = verdict(ConsumedField::Unobserved, Some(Coverage::Observed));
    assert_ne!(unobserved, a, "the evidence was ignored");
    assert_eq!(unobserved, verdict(ConsumedField::Unobserved, None));
}
