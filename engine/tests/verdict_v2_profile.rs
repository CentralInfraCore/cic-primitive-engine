//! `evaluate_and_build_v2` builds a verdict only under the PoC numeric profile (`cic-poc-numeric/1`, the one the protocol 2 command speaks). A
//! caller that names the ADR 64-bit profile gets `E_PLAN_INVALID`, not a verdict under a profile the protocol does not define. Mutation of the
//! guard (`!=` to `==`) showed that nothing called the function with the other profile.

use cic_primitive_engine::conformance::{CompareType, Coverage, Observation};
use cic_primitive_engine::elemid::Profile;
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, IntentEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::plan::{ConsumedField, FieldPlan};
use cic_primitive_engine::plan_v2::ConformancePlanV2;
use cic_primitive_engine::reader::Value;
use cic_primitive_engine::verdict_v2::{evaluate_and_build_v2, BuildError};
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

fn build(profile: Profile) -> Result<(), BuildError> {
    let intent = object(FieldEvidence::Intent(IntentEvidence::Authored(Some(
        Value::Str("x".into()),
    ))));
    let observed = object(FieldEvidence::Observation(ConsumedField::Observed(
        Value::Str("x".into()),
    )));
    let mut obs = Observation::new();
    obs.set("$.a", Coverage::Observed);
    let plan = ConformancePlanV2 {
        scalars: vec![FieldPlan {
            path: "$.a".into(),
            compare: CompareType::Exact,
        }],
        collections: vec![],
    };
    evaluate_and_build_v2(&intent, &observed, &obs, &plan, profile).map(|_| ())
}

#[test]
fn the_poc_profile_builds_a_verdict() {
    assert!(build(Profile::PoC).is_ok());
}

#[test]
fn another_profile_is_refused_as_an_invalid_plan() {
    match build(Profile::Adr) {
        Err(BuildError::Refused(r)) => assert_eq!(r.code, "E_PLAN_INVALID"),
        Err(BuildError::Internal(m)) => panic!("an internal error, not a refusal: {m}"),
        Ok(()) => panic!("a verdict was built under the ADR profile"),
    }
}
