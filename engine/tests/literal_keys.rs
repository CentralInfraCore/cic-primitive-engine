//! A path is names, never a literal key that happens to contain a separator.

use std::collections::{BTreeMap, BTreeSet};

use cic_primitive_engine::conformance::{CompareType, Coverage, FieldVerdict, Observation};
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::plan::{evaluate_checked, ConformancePlan, ConsumedField, FieldPlan};
use cic_primitive_engine::reader::Value;

#[test]
fn a_literal_key_with_a_separator_does_not_cover_the_nested_path() {
    let key = "a/b".to_string();
    let fields = BTreeMap::from([(
        key.clone(),
        MaterializedField {
            capability: Capability::Implemented,
            evidence: FieldEvidence::Observation(ConsumedField::Observed(Value::Str("x".into()))),
        },
    )]);
    let object = MaterializedObject::try_new(fields, &BTreeSet::from([key])).expect("object");
    let plan = ConformancePlan {
        scalars: vec![FieldPlan {
            path: "/a/b".into(),
            compare: CompareType::Exact,
        }],
        collections: vec![],
    };
    let obs = Observation::new();
    assert_eq!(obs.coverage("/a/b"), Coverage::Unobserved);
    let verdict = evaluate_checked(&object, &object, &obs, &plan).expect("evaluated");
    assert_eq!(verdict.fields["/a/b"], FieldVerdict::Unobserved);
}
