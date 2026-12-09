//! The seven asymmetric verdict-level pairs (`fixtures/elemid/verdict-pairs.json`) on the Rust protocol 2 evaluation, under both
//! orders of both lists: the Rust peer of `go/plan/plan_v2_test.go`.

use cic_primitive_engine::conformance::{CompareType, Coverage, Observation};
use cic_primitive_engine::elemid::identities;
use cic_primitive_engine::elemid::{KeyKind, KeySpec, Profile};
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, IntentEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::plan::{ConsumedField, FieldPlan, ObjectConformance};
use cic_primitive_engine::plan_v2::{evaluate_v2, CollectionPlanV2, ConformancePlanV2};
use cic_primitive_engine::reader::{BigIntValue, Map, Value};
use std::collections::{BTreeMap, BTreeSet};

fn to_value(j: &serde_json::Value) -> Value {
    match j {
        serde_json::Value::Null => Value::Null,
        serde_json::Value::Bool(b) => Value::Bool(*b),
        serde_json::Value::Number(n) => n.as_i64().map_or_else(
            || {
                n.as_u64().map_or_else(
                    || Value::Float(n.as_f64().expect("f")),
                    |u| Value::BigInt(BigIntValue::try_new(u.to_string()).expect("digits")),
                )
            },
            Value::Int,
        ),
        serde_json::Value::String(s) => Value::Str(s.clone()),
        serde_json::Value::Array(a) => Value::Seq(a.iter().map(to_value).collect()),
        serde_json::Value::Object(o) => Value::Map(
            Map::from_pairs(o.iter().map(|(k, v)| (k.clone(), to_value(v)))).expect("unique"),
        ),
    }
}

fn object(list: Vec<Value>, observed: bool) -> MaterializedObject {
    let evidence = if observed {
        FieldEvidence::Observation(ConsumedField::Observed(Value::Seq(list)))
    } else {
        FieldEvidence::Intent(IntentEvidence::Authored(Some(Value::Seq(list))))
    };
    let mut fields = BTreeMap::new();
    fields.insert(
        "tags".to_string(),
        MaterializedField {
            capability: Capability::Implemented,
            evidence,
        },
    );
    let keys: BTreeSet<String> = ["tags".to_string()].into_iter().collect();
    MaterializedObject::try_new(fields, &keys).expect("object")
}

#[test]
fn the_asymmetric_pairs_under_both_orders() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/elemid/verdict-pairs.json"
    ))
    .expect("pairs");
    let pairs: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let pairs = pairs.as_array().expect("array");
    assert_eq!(pairs.len(), 7);
    for p in pairs {
        let id = p["id"].as_str().expect("id");
        let keys: Vec<KeySpec> = p["keys"]
            .as_array()
            .expect("keys")
            .iter()
            .map(|k| KeySpec {
                name: k["name"].as_str().expect("n").to_string(),
                kind: if k["type"] == "integer" {
                    KeyKind::Integer
                } else {
                    KeyKind::String
                },
            })
            .collect();
        // an element that is not in the observed list is absent there, not observed
        let there: Vec<Value> = p["observed"]
            .as_array()
            .expect("list")
            .iter()
            .map(to_value)
            .collect();
        let there = identities(&keys, &there, Profile::PoC).unwrap_or_default();
        let mut obs = Observation::new();
        for path in p["protocol2_observation_paths"].as_array().expect("paths") {
            let path = path.as_str().expect("path");
            let seen = there
                .iter()
                .any(|id| path.starts_with(&format!("$.tags{id}")));
            obs.set(
                path,
                if seen {
                    Coverage::Observed
                } else {
                    Coverage::Absent
                },
            );
        }
        let plan = ConformancePlanV2 {
            scalars: vec![],
            collections: vec![CollectionPlanV2 {
                path: "$.tags".into(),
                keys,
                elements: vec![FieldPlan {
                    path: "$.value".into(),
                    compare: CompareType::Exact,
                }],
            }],
        };
        let list = |k: &str, rev: bool| -> Vec<Value> {
            let mut v: Vec<Value> = p[k]
                .as_array()
                .expect("list")
                .iter()
                .map(to_value)
                .collect();
            if rev {
                v.reverse();
            }
            v
        };
        for ri in [false, true] {
            for ro in [false, true] {
                let got = evaluate_v2(
                    &object(list("intent", ri), false),
                    &object(list("observed", ro), true),
                    &obs,
                    &plan,
                    Profile::PoC,
                );
                let exp = &p["protocol2_expect"];
                if let Some(r) = exp.get("refusal") {
                    let e = got.expect_err(id);
                    assert_eq!(
                        (e.code, e.side),
                        (
                            r["code"].as_str().expect("c"),
                            r["side"].as_str().expect("s")
                        ),
                        "{id} {ri} {ro}"
                    );
                } else {
                    let v = got.unwrap_or_else(|e| panic!("{id}: refused {e:?}"));
                    assert_ne!(v.object, ObjectConformance::Conformant, "{id} {ri} {ro}");
                }
            }
        }
    }
}

#[test]
fn a_matching_keyed_list_is_conformant_in_any_order_and_a_changed_value_drifts() {
    let k = vec![KeySpec {
        name: "key".into(),
        kind: KeyKind::String,
    }];
    let el = |key: &str, v: &str| {
        Value::Map(
            Map::from_pairs([
                ("key".to_string(), Value::Str(key.into())),
                ("value".to_string(), Value::Str(v.into())),
            ])
            .expect("map"),
        )
    };
    let mut obs = Observation::new();
    obs.set("$.tags", Coverage::Observed);
    obs.set("$.tags[{key=\"env\"}].value", Coverage::Observed);
    obs.set("$.tags[{key=\"owner\"}].value", Coverage::Observed);
    let plan = ConformancePlanV2 {
        scalars: vec![],
        collections: vec![CollectionPlanV2 {
            path: "$.tags".into(),
            keys: k,
            elements: vec![FieldPlan {
                path: "$.value".into(),
                compare: CompareType::Exact,
            }],
        }],
    };
    let a = vec![el("env", "prod"), el("owner", "net")];
    let b = vec![el("owner", "net"), el("env", "prod")];
    for ob in [a.clone(), b] {
        let v = evaluate_v2(
            &object(a.clone(), false),
            &object(ob, true),
            &obs,
            &plan,
            Profile::PoC,
        )
        .expect("verdict");
        assert_eq!(v.object, ObjectConformance::Conformant);
        assert!(v.fields.contains_key("$.tags[{key=\"env\"}].value") && v.fields.len() == 2);
    }
    let drift = vec![el("env", "dev"), el("owner", "net")];
    let v = evaluate_v2(
        &object(a, false),
        &object(drift, true),
        &obs,
        &plan,
        Profile::PoC,
    )
    .expect("verdict");
    assert_eq!(v.object, ObjectConformance::Drift);
}

#[test]
fn a_malformed_plan_is_a_refusal_not_a_panic() {
    let bad = ConformancePlanV2 {
        scalars: vec![FieldPlan {
            path: "/a".into(),
            compare: CompareType::Exact,
        }],
        collections: vec![],
    };
    assert_eq!(bad.validate().expect_err("bad").code, "E_PLAN_INVALID");
    let no_key = ConformancePlanV2 {
        scalars: vec![],
        collections: vec![CollectionPlanV2 {
            path: "$.t".into(),
            keys: vec![],
            elements: vec![],
        }],
    };
    assert!(no_key.validate().is_err());
}
