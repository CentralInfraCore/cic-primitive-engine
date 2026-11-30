//! `ConformancePlanV2::validate` (protocol 2): strict canonical field paths, no repeated path, a key for every collection. Each case breaks exactly one rule,
//! so that a check that is joined to its neighbour by the wrong operator cannot hide: mutation of `validate` showed that the plan fixtures never put an invalid
//! path next to a path that is not repeated, nor a valid path next to a repeated one.

use cic_primitive_engine::conformance::CompareType;
use cic_primitive_engine::elemid::{KeyKind, KeySpec};
use cic_primitive_engine::plan::FieldPlan;
use cic_primitive_engine::plan_v2::{CollectionPlanV2, ConformancePlanV2, PLAN_INVALID};

fn fp(path: &str) -> FieldPlan {
    FieldPlan {
        path: path.to_string(),
        compare: CompareType::Exact,
    }
}

fn coll(path: &str, keyed: bool, elements: &[&str]) -> CollectionPlanV2 {
    CollectionPlanV2 {
        path: path.to_string(),
        keys: if keyed {
            vec![KeySpec {
                name: "key".to_string(),
                kind: KeyKind::String,
            }]
        } else {
            vec![]
        },
        elements: elements.iter().map(|p| fp(p)).collect(),
    }
}

fn refused(plan: &ConformancePlanV2) -> bool {
    plan.validate()
        .is_err_and(|r| r.code == PLAN_INVALID && r.side.is_empty())
}

#[test]
fn a_valid_plan_is_accepted() {
    let plan = ConformancePlanV2 {
        scalars: vec![fp("$.cidr_block")],
        collections: vec![coll("$.tags", true, &["$.value", "$.other"])],
    };
    assert!(plan.validate().is_ok());
    assert!(ConformancePlanV2::default().validate().is_ok());
}

#[test]
fn each_broken_rule_is_refused_alone() {
    let ok = || ConformancePlanV2 {
        scalars: vec![fp("$.a")],
        collections: vec![coll("$.tags", true, &["$.value"])],
    };
    // a scalar path that is not a canonical field path, and is not repeated
    for bad in ["a", "$", "$.tags[{key=\"x\"}]", "$.a[0]", ""] {
        let mut p = ok();
        p.scalars.push(fp(bad));
        assert!(refused(&p), "scalar path {bad:?}");
    }
    // a scalar path that is valid and repeated
    let mut p = ok();
    p.scalars.push(fp("$.a"));
    assert!(refused(&p), "a repeated scalar path");
    // a collection path that is not a canonical field path, and is not repeated
    for bad in ["tags", "$", "$.tags[{key=\"x\"}]"] {
        let mut p = ok();
        p.collections.push(coll(bad, true, &["$.value"]));
        assert!(refused(&p), "collection path {bad:?}");
    }
    // a collection path that is valid and repeated: of a scalar, and of another collection
    let mut p = ok();
    p.collections.push(coll("$.a", true, &["$.value"]));
    assert!(refused(&p), "a collection on a scalar's path");
    let mut p = ok();
    p.collections.push(coll("$.tags", true, &["$.value"]));
    assert!(refused(&p), "a repeated collection path");
    // a collection without a key
    let mut p = ok();
    p.collections.push(coll("$.other", false, &["$.value"]));
    assert!(refused(&p), "a collection without a key");
    // an element path that is not a canonical field path, and is not repeated
    for bad in ["value", "$", "$.v[{key=\"x\"}]"] {
        let mut p = ok();
        p.collections[0].elements.push(fp(bad));
        assert!(refused(&p), "element path {bad:?}");
    }
    // an element path that is valid and repeated within its collection
    let mut p = ok();
    p.collections[0].elements.push(fp("$.value"));
    assert!(refused(&p), "a repeated element path");
    // the same element path in two different collections is fine: the rule is per collection
    let mut p = ok();
    p.collections.push(coll("$.other", true, &["$.value"]));
    assert!(
        p.validate().is_ok(),
        "the same element path in another collection"
    );
}
