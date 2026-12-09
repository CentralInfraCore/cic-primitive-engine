//! The numeric contract at the library boundary: what JSON cannot write (NaN, infinities), the reader's refusal of an
//! underflow, and the identity text of floats against the independent reference.

use std::collections::{BTreeMap, BTreeSet};

use cic_primitive_engine::materialized::{Capability, IntentEvidence};
use cic_primitive_engine::plan::{evaluate_checked, ConsumedField};
use cic_primitive_engine::plan_v2::{evaluate_v2, ConformancePlanV2};
use cic_primitive_engine::reader::{self, Value};
use cic_primitive_engine::{
    compare, Collection, CollectionTopology, CompareType, ConformancePlan, FieldEvidence,
    MaterializedField, MaterializedObject, Observation, Stage,
};

fn object(value: Value, intent: bool) -> MaterializedObject {
    let evidence = if intent {
        FieldEvidence::Intent(IntentEvidence::Authored(Some(value)))
    } else {
        FieldEvidence::Observation(ConsumedField::Observed(value))
    };
    let fields = BTreeMap::from([(
        "a".to_string(),
        MaterializedField {
            capability: Capability::Implemented,
            evidence,
        },
    )]);
    MaterializedObject::try_new(fields, &BTreeSet::from(["a".to_string()])).expect("object")
}

#[test]
fn the_library_refuses_a_non_finite_number() {
    let plan = ConformancePlan {
        scalars: vec![],
        collections: vec![],
    };
    let plan_v2 = ConformancePlanV2 {
        scalars: vec![],
        collections: vec![],
    };
    let profile = cic_primitive_engine::elemid::Profile::PoC;
    for bad in [f64::NAN, f64::INFINITY, f64::NEG_INFINITY] {
        for value in [
            Value::Float(bad),
            Value::Seq(vec![Value::Int(1), Value::Float(bad)]),
        ] {
            for side in ["intent", "observed"] {
                let pick = |s: &str| {
                    if s == side {
                        value.clone()
                    } else {
                        Value::Int(1)
                    }
                };
                let intent = object(pick("intent"), true);
                let observed = object(pick("observed"), false);
                let obs = Observation::new();
                let r = evaluate_checked(&intent, &observed, &obs, &plan).expect_err("v1");
                assert_eq!((r.code, r.side), ("E_REQUEST_INVALID", side), "{bad}");
                let r = evaluate_v2(&intent, &observed, &obs, &plan_v2, profile).expect_err("v2");
                assert_eq!((r.code, r.side), ("E_REQUEST_INVALID", side), "{bad}");
            }
        }
    }
}

#[test]
fn an_underflow_is_refused_by_the_reader() {
    for text in [
        "1e-400",
        "-1e-400",
        "2e-324",
        "!!float 1e-400",
        "0.0000001e-400",
    ] {
        let doc = format!("a: {text}\n");
        let err = reader::parse(doc.as_bytes(), Stage::Read, "$", "test").expect_err(text);
        assert!(format!("{err}").contains("reads as zero"), "{text}: {err}");
    }
    for text in [
        "0",
        "0.0",
        "-0.0",
        "0e-400",
        "-0.000e5",
        "5e-324",
        "4e-324",
        "\"1e-400\"",
    ] {
        let doc = format!("a: {text}\n");
        assert!(
            reader::parse(doc.as_bytes(), Stage::Read, "$", "test").is_ok(),
            "{text}"
        );
    }
}

#[test]
fn the_identity_text_of_floats_matches_the_reference() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/numeric-identity/identity.json"
    );
    let bytes = std::fs::read(path).expect("corpus");
    let doc = reader::parse(&bytes, Stage::Read, "$", "identity.json").expect("corpus parses");
    let Value::Map(doc) = doc else { panic!("map") };
    let Some(Value::Seq(cases)) = doc.get("cases") else {
        panic!("cases")
    };
    assert!(cases.len() > 1000);
    let set = Collection {
        topology: CollectionTopology::Set,
        keys: vec![],
    };
    for case in cases {
        let Value::Seq(pair) = case else {
            panic!("pair")
        };
        let (Value::Str(hex), Value::Str(want)) = (&pair[0], &pair[1]) else {
            panic!("strings")
        };
        let f = f64::from_bits(u64::from_str_radix(hex, 16).expect("hex"));
        assert_eq!(set.element_key(&Value::Float(f)), *want, "{hex} {f}");
    }
}

/// The library compares decimal values, as the Go library does, keeps a literal a float would round, and holds every number
/// to the digit limit.
#[test]
fn the_library_compares_decimal_values() {
    let read = |text: &str| {
        let Value::Map(m) =
            reader::parse(format!("a: {text}\n").as_bytes(), Stage::Read, "$", "x").expect(text)
        else {
            panic!("{text}")
        };
        m.get("a").expect("a").clone()
    };
    let numeric = |a: &Value, b: &Value| compare(a, b, CompareType::Numeric);
    let tenth = Value::Str("0.1".into());
    assert_eq!(numeric(&Value::Float(0.1), &tenth), (true, true));
    assert_eq!(
        numeric(
            &Value::Float(1e23),
            &Value::Str("100000000000000000000000".into())
        ),
        (true, true)
    );
    let long = read("1.00000000000000001");
    assert!(
        matches!(&long, Value::Decimal(d) if d.as_str() == "1.00000000000000001" && d.value() == 1.0)
    );
    assert_eq!(long.to_plain_string(), "1");
    assert_eq!(numeric(&long, &Value::Float(1.0)), (false, true));
    assert_eq!(numeric(&long, &long), (true, true));
    assert_eq!(
        compare(&long, &Value::Int(1), CompareType::Exact),
        (true, true)
    );
    for held in ["0.1", "0.10", "15e-1", "1e23", "0.0", "-0.0", "5e-324"] {
        assert!(matches!(read(held), Value::Float(_)), "{held}");
    }
    let set = Collection {
        topology: CollectionTopology::Set,
        keys: vec![],
    };
    assert_eq!(set.element_key(&long), "");
    let at = "7".repeat(4096);
    let over = "7".repeat(4097);
    for (text, accepted) in [
        (at.clone(), true),
        (over.clone(), false),
        (format!("1.{at}"), false),
        (format!("0.0e{over}"), false),
    ] {
        let value = read(&text);
        let plan = ConformancePlan {
            scalars: vec![],
            collections: vec![],
        };
        let result = evaluate_checked(
            &object(value.clone(), true),
            &object(Value::Int(1), false),
            &Observation::new(),
            &plan,
        );
        assert_eq!(result.is_ok(), accepted, "{} digits", text.len());
        if !accepted {
            assert_eq!(set.element_key(&value), "");
            assert_eq!(numeric(&value, &value), (false, false));
        }
    }
    let text = Value::Str(over);
    assert_eq!(numeric(&text, &text), (false, false));
}

/// A string that writes an exponent over the limit is not a number, in the same way as in Go; a float no canonical form
/// exists for is not comparable, never a panic; a zero counts as a digit.
#[test]
fn the_exponent_limit_and_the_non_finite_compare() {
    let text = |t: &str| Value::Str(t.to_string());
    let numeric = |a: &Value, b: &Value| compare(a, b, CompareType::Numeric);
    let started = std::time::Instant::now();
    for (a, b, want) in [
        ("1e8192", "1e8192", (true, true)),
        ("1e8193", "1e8193", (false, false)),
        ("0e9999999", "0", (false, false)),
        ("1e-8193", "1e-8193", (false, false)),
        ("0x1p10000001", "0x1p10000001", (false, false)),
        ("1e999999999/3", "1/3", (false, false)),
        ("12/014", "1", (false, false)),
        ("0_8/3", "8/3", (false, false)),
        ("0_1/3", "1/3", (false, false)),
        ("-014/3", "-14/3", (false, false)),
        ("+0_8/3", "8/3", (false, false)),
        ("010", "10", (true, true)),
        ("014", "14", (true, true)),
        ("010/3", "010/3", (false, false)),
        ("0/5", "0", (true, true)),
        ("12/12", "1", (true, true)),
        // a hexadecimal text whose last digits follow an `e` is read as having an exponent, as in Go
        ("0x1e8192", "0x1e8192", (true, true)),
        ("0x1e8193", "0x1e8193", (false, false)),
        ("1e100000/3", "1e100000/3", (false, false)),
        ("1/3e100000", "1/3e100000", (false, false)),
        ("1e+-5", "1e+-5", (false, false)),
        ("1/10", "1e-1", (true, true)),
        ("1e0000000008192", "1e8192", (true, true)),
    ] {
        assert_eq!(numeric(&text(a), &text(b)), want, "{a} {b}");
    }
    assert!(started.elapsed().as_secs() < 5, "no huge power is computed");
    for bad in [f64::NAN, f64::INFINITY, f64::NEG_INFINITY] {
        for (a, b) in [
            (Value::Float(bad), Value::Int(1)),
            (Value::Int(1), Value::Float(bad)),
            (Value::Float(bad), Value::Float(bad)),
        ] {
            for kind in [CompareType::Exact, CompareType::Numeric] {
                assert_eq!(compare(&a, &b, kind), (false, false), "{bad} {kind:?}");
            }
        }
    }
    let zeros = |n: usize| {
        Value::BigInt(
            cic_primitive_engine::reader::BigIntValue::try_new(format!("1{}", "0".repeat(n)))
                .expect("digits"),
        )
    };
    for (digits, accepted) in [(4095, true), (4096, false)] {
        let plan = ConformancePlan {
            scalars: vec![],
            collections: vec![],
        };
        let result = evaluate_checked(
            &object(zeros(digits), true),
            &object(Value::Int(1), false),
            &Observation::new(),
            &plan,
        );
        assert_eq!(result.is_ok(), accepted, "{} digits", digits + 1);
    }
}
