//! A comparison that did not happen shows no conformance.

use std::collections::BTreeMap;

use cic_primitive_engine::plan::{aggregate, ObjectConformance};
use cic_primitive_engine::plan_v2::{CollectionPlanV2, ConformancePlanV2};

#[test]
fn no_field_verdict_is_incomplete() {
    assert_eq!(aggregate(&BTreeMap::new()), ObjectConformance::Incomplete);
}

#[test]
fn a_list_compared_in_no_field_is_not_a_plan() {
    let plan = ConformancePlanV2 {
        scalars: vec![],
        collections: vec![CollectionPlanV2 {
            path: "$.l".into(),
            keys: vec![cic_primitive_engine::elemid::KeySpec {
                name: "k".into(),
                kind: cic_primitive_engine::elemid::KeyKind::String,
            }],
            elements: vec![],
        }],
    };
    assert_eq!(plan.validate().expect_err("refused").code, "E_PLAN_INVALID");
}
