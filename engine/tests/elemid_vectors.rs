//! The shared element-identity vectors (`fixtures/elemid/vectors.json`), under every permutation of the elements: the Rust peer
//! of `go/elemid`'s test. The vectors are the contract; this file only maps JSON to the engine's value tree.

use cic_primitive_engine::elemid::{codes, identities, KeyKind, KeySpec, Profile, POC_LIMIT};
use cic_primitive_engine::reader::{BigIntValue, Map, Value};

fn to_value(j: &serde_json::Value) -> Value {
    match j {
        serde_json::Value::Null => Value::Null,
        serde_json::Value::Bool(b) => Value::Bool(*b),
        serde_json::Value::Number(n) => {
            if let Some(i) = n.as_i64() {
                Value::Int(i)
            } else if let Some(u) = n.as_u64() {
                Value::BigInt(BigIntValue::try_new(u.to_string()).expect("digits"))
            } else {
                Value::Float(n.as_f64().expect("float"))
            }
        }
        serde_json::Value::String(s) => Value::Str(s.clone()),
        serde_json::Value::Array(a) => Value::Seq(a.iter().map(to_value).collect()),
        serde_json::Value::Object(o) => Value::Map(
            Map::from_pairs(o.iter().map(|(k, v)| (k.clone(), to_value(v)))).expect("unique keys"),
        ),
    }
}

fn permutations(n: usize) -> Vec<Vec<usize>> {
    fn rec(n: usize, cur: &mut Vec<usize>, used: &mut Vec<bool>, out: &mut Vec<Vec<usize>>) {
        if cur.len() == n {
            out.push(cur.clone());
            return;
        }
        for i in 0..n {
            if !used[i] {
                used[i] = true;
                cur.push(i);
                rec(n, cur, used, out);
                cur.pop();
                used[i] = false;
            }
        }
    }
    let mut out = Vec::new();
    rec(n, &mut Vec::new(), &mut vec![false; n], &mut out);
    out
}

#[test]
fn shared_vectors_under_every_permutation() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/elemid/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let cases = doc["cases"].as_array().expect("cases");
    assert!(
        cases.len() >= 60,
        "only {} vectors: an empty corpus trivially passes",
        cases.len()
    );
    for c in cases {
        let id = c["id"].as_str().expect("id");
        let keys: Vec<KeySpec> = c["keys"]
            .as_array()
            .expect("keys")
            .iter()
            .map(|k| KeySpec {
                name: k["name"].as_str().expect("name").to_string(),
                kind: match k["type"].as_str().expect("type") {
                    "string" => KeyKind::String,
                    "integer" => KeyKind::Integer,
                    other => KeyKind::Other(other.to_string()),
                },
            })
            .collect();
        let elems: Vec<Value> = c["elements"]
            .as_array()
            .expect("elements")
            .iter()
            .map(to_value)
            .collect();
        for perm in permutations(elems.len()) {
            let list: Vec<Value> = perm.iter().map(|&i| elems[i].clone()).collect();
            let got = identities(&keys, &list, Profile::PoC);
            if let Some(want) = c["expect"]["error"].as_str() {
                assert_eq!(got, Err(want), "{id} {perm:?}");
            } else {
                let all: Vec<&str> = c["expect"]["identities"]
                    .as_array()
                    .expect("ids")
                    .iter()
                    .map(|s| s.as_str().expect("s"))
                    .collect();
                let want: Vec<String> = perm.iter().map(|&i| all[i].to_string()).collect();
                assert_eq!(got, Ok(want), "{id} {perm:?}");
            }
        }
    }
}

#[test]
fn the_adr_range_without_the_profile() {
    let keys = [KeySpec {
        name: "n".into(),
        kind: KeyKind::Integer,
    }];
    let one = |v: Value| {
        vec![Value::Map(
            Map::from_pairs([("n".to_string(), v)]).expect("map"),
        )]
    };
    assert_eq!(
        identities(&keys, &one(Value::Int(1 << 53)), Profile::Adr),
        Ok(vec!["[{n=9007199254740992}]".to_string()])
    );
    assert_eq!(
        identities(&keys, &one(Value::Int(i64::MAX)), Profile::Adr),
        Ok(vec!["[{n=9223372036854775807}]".to_string()])
    );
    let big = Value::BigInt(BigIntValue::try_new("9223372036854775808").expect("digits"));
    assert_eq!(
        identities(&keys, &one(big.clone()), Profile::Adr),
        Err(codes::INTEGER_RANGE)
    );
    assert_eq!(
        identities(&keys, &one(big), Profile::PoC),
        Err(codes::NUMERIC_PROFILE)
    );
    assert_eq!(
        identities(&keys, &one(Value::Int(POC_LIMIT)), Profile::PoC),
        Ok(vec!["[{n=9007199254740991}]".to_string()])
    );
    assert_eq!(
        identities(&keys, &one(Value::Int(POC_LIMIT + 1)), Profile::PoC),
        Err(codes::NUMERIC_PROFILE)
    );
    assert_eq!(
        identities(&keys, &one(Value::Float(1.0)), Profile::PoC),
        Err(codes::KEY_TYPE)
    );
}

#[test]
fn the_legacy_collisions_are_distinct_identities() {
    let two = [
        KeySpec {
            name: "name".into(),
            kind: KeyKind::String,
        },
        KeySpec {
            name: "zone".into(),
            kind: KeyKind::String,
        },
    ];
    let rec = |n: &str, z: &str| {
        vec![Value::Map(
            Map::from_pairs([
                ("name".to_string(), Value::Str(n.into())),
                ("zone".to_string(), Value::Str(z.into())),
            ])
            .expect("map"),
        )]
    };
    let a = identities(&two, &rec("a", "b,zone=c"), Profile::PoC).expect("a");
    let b = identities(&two, &rec("a,zone=b", "c"), Profile::PoC).expect("b");
    assert_ne!(a, b);
}
