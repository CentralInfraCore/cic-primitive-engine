//! The order of the checks of `cic-elemid/1` (`docs/ELEMENT-IDENTITY.md`): the lowest phase present anywhere in the list decides the code, inside a phase the
//! smaller code, never the position of an element. Each case puts two different problems in one list, one per element, so that the answer shows which phase
//! wins; every case is run under both orders of the elements. The shared vectors (`fixtures/elemid/vectors.json`) hold one problem per case or the same
//! element for both, and mutation of `phase` showed that the order between the phases was not reached by them. Also the one spelling of a string value.

use cic_primitive_engine::elemid::{codes, identities, KeyKind, KeySpec, Profile};
use cic_primitive_engine::reader::{BigIntValue, Map, Value};

fn key(name: &str, kind: KeyKind) -> KeySpec {
    KeySpec {
        name: name.to_string(),
        kind,
    }
}

fn rec(pairs: Vec<(&str, Value)>) -> Value {
    Value::Map(
        Map::from_pairs(pairs.into_iter().map(|(k, v)| (k.to_string(), v))).expect("unique keys"),
    )
}

fn s(x: &str) -> Value {
    Value::Str(x.to_string())
}

/// The refusal under both orders of the elements: it must be the same one.
fn refusal(keys: &[KeySpec], elems: &[Value], p: Profile) -> &'static str {
    let forward = identities(keys, elems, p).expect_err("a refusal");
    let mut reversed: Vec<Value> = elems.to_vec();
    reversed.reverse();
    let backward = identities(keys, &reversed, p).expect_err("a refusal");
    assert_eq!(
        forward, backward,
        "the code depends on the position of an element"
    );
    forward
}

#[test]
fn a_declaration_error_reached_through_a_later_key_beats_an_element_error() {
    // element 0 lacks `key` (phase 4); element 1 has it, and then meets the bad second key (phase 2)
    let elems = [rec(vec![]), rec(vec![("key", s("x"))])];
    for (bad, kind, want) in [
        ("", KeyKind::String, codes::EMPTY_NAME),
        ("a\u{1}b", KeyKind::String, codes::SYNTAX),
        (
            "flag",
            KeyKind::Other("boolean".to_string()),
            codes::KEY_UNSUPPORTED,
        ),
    ] {
        let keys = [key("key", KeyKind::String), key(bad, kind)];
        assert_eq!(refusal(&keys, &elems, Profile::PoC), want, "{bad:?}");
    }
}

#[test]
fn an_element_that_is_not_a_record_beats_a_missing_key() {
    let keys = [key("key", KeyKind::String)];
    let elems = [s("env"), rec(vec![])];
    assert_eq!(refusal(&keys, &elems, Profile::PoC), codes::NOT_RECORD);
}

#[test]
fn a_key_type_error_beats_a_duplicate() {
    let keys = [key("key", KeyKind::String)];
    let elems = [
        rec(vec![("key", s("env"))]),
        rec(vec![("key", s("env"))]),
        rec(vec![("key", Value::Int(5))]),
    ];
    assert_eq!(refusal(&keys, &elems, Profile::PoC), codes::KEY_TYPE);
}

#[test]
fn an_integer_range_error_beats_a_duplicate_and_a_missing_key_beats_it() {
    let keys = [key("v", KeyKind::Integer)];
    let big =
        Value::BigInt(BigIntValue::try_new("9223372036854775808".to_string()).expect("digits"));
    let dup_and_range = [
        rec(vec![("v", Value::Int(1))]),
        rec(vec![("v", Value::Int(1))]),
        rec(vec![("v", big.clone())]),
    ];
    assert_eq!(
        refusal(&keys, &dup_and_range, Profile::Adr),
        codes::INTEGER_RANGE
    );
    assert_eq!(
        refusal(&keys, &dup_and_range, Profile::PoC),
        codes::NUMERIC_PROFILE
    );
    // phase 4 (a missing key) is below phase 7
    let missing_and_range = [rec(vec![]), rec(vec![("v", big)])];
    assert_eq!(
        refusal(&keys, &missing_and_range, Profile::Adr),
        codes::KEY_MISSING
    );
}

#[test]
fn a_string_value_has_one_spelling() {
    let keys = [key("k", KeyKind::String)];
    let one = |v: &str| {
        identities(&keys, &[rec(vec![("k", s(v))])], Profile::PoC)
            .expect("an identity")
            .remove(0)
    };
    // U+0020 is written as it is; U+001F is the last control character and is escaped; the named escapes and the quote and the backslash
    assert_eq!(one("a b"), "[{k=\"a b\"}]");
    assert_eq!(one("a\u{1f}b"), "[{k=\"a\\u001fb\"}]");
    assert_eq!(one("a\u{1}b"), "[{k=\"a\\u0001b\"}]");
    assert_eq!(one("\u{8}\u{c}\n\r\t"), "[{k=\"\\b\\f\\n\\r\\t\"}]");
    assert_eq!(one("q\"b\\"), "[{k=\"q\\\"b\\\\\"}]");
    assert_eq!(one("é~"), "[{k=\"é~\"}]");
}
