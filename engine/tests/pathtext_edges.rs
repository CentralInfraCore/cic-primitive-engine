//! The edges of the ADR 0006 path text (`cic-path/1`) that the shared vectors do not reach: the first printable character, the ends of the text, the
//! short and the `\u00xx` escapes, and a value that stops at the end of the text. Each call runs under a deadline, so a reader whose cursor stands still
//! is a failed assertion and not only a timeout of the mutation harness. Mutation of `pathtext.rs` (PR #71) showed these edges unreached.

use cic_primitive_engine::pathtext::{codes, format, parse, Comp, CompValue, Seg};
use std::{sync::mpsc, thread, time::Duration};

/// `parse` with a deadline.
fn p(text: &str) -> Result<Vec<Seg>, (&'static str, Option<usize>)> {
    let (tx, rx) = mpsc::channel();
    let owned = text.to_string();
    thread::spawn(move || {
        let _ = tx.send(parse(&owned).map_err(|e| (e.code, e.offset)));
    });
    rx.recv_timeout(Duration::from_secs(5))
        .unwrap_or_else(|_| panic!("parse did not terminate on {text:?}"))
}

fn f(segs: &[Seg]) -> Result<String, &'static str> {
    let (tx, rx) = mpsc::channel();
    let owned = segs.to_vec();
    thread::spawn(move || {
        let _ = tx.send(format(&owned).map_err(|e| e.code));
    });
    rx.recv_timeout(Duration::from_secs(5))
        .unwrap_or_else(|_| panic!("format did not terminate on {segs:?}"))
}

fn one_str(text: &str) -> String {
    match p(text)
        .unwrap_or_else(|e| panic!("{text:?}: {e:?}"))
        .as_slice()
    {
        [Seg::Field(_), Seg::Item(c)] => match &c[0].value {
            CompValue::Str(s) => s.clone(),
            other => panic!("{text:?}: not a string: {other:?}"),
        },
        other => panic!("{text:?}: {other:?}"),
    }
}

#[test]
fn a_space_is_a_name_character_and_a_string_character() {
    assert_eq!(p("$.a b").unwrap(), vec![Seg::Field("a b".into())]);
    assert_eq!(one_str("$.t[{k=\"a b\"}]"), "a b");
    assert_eq!(f(&[Seg::Field("a b".into())]).unwrap(), "$.a b");
    let item = Seg::Item(vec![Comp {
        name: "k".into(),
        value: CompValue::Str("a b".into()),
    }]);
    assert_eq!(
        f(&[Seg::Field("t".into()), item]).unwrap(),
        "$.t[{k=\"a b\"}]"
    );
}

#[test]
fn the_control_characters_end_at_u001f_and_del() {
    assert_eq!(p("$.a\u{1f}b"), Err((codes::SYNTAX, Some(3))));
    assert_eq!(p("$.a\u{7f}b"), Err((codes::SYNTAX, Some(3))));
    assert_eq!(p("$.t[{k=\"a\u{1f}b\"}]"), Err((codes::SYNTAX, Some(9))));
    assert_eq!(p("$.t[{k=\"a\u{1}b\"}]"), Err((codes::SYNTAX, Some(9))));
    assert_eq!(f(&[Seg::Field("a\u{1f}b".into())]), Err(codes::SYNTAX));
    assert_eq!(f(&[Seg::Field("a\u{7f}b".into())]), Err(codes::SYNTAX));
}

#[test]
fn the_short_escapes_and_the_u00xx_escape() {
    assert_eq!(one_str("$.t[{k=\"a\\bb\"}]"), "a\u{8}b");
    assert_eq!(one_str("$.t[{k=\"a\\fb\"}]"), "a\u{c}b");
    assert_eq!(one_str("$.t[{k=\"a\\nb\"}]"), "a\nb");
    assert_eq!(one_str("$.t[{k=\"a\\rb\"}]"), "a\rb");
    assert_eq!(one_str("$.t[{k=\"a\\tb\"}]"), "a\tb");
    assert_eq!(one_str("$.t[{k=\"a\\\"b\"}]"), "a\"b");
    assert_eq!(one_str("$.t[{k=\"a\\\\b\"}]"), "a\\b");
    assert_eq!(one_str("$.t[{k=\"a\\u001fb\"}]"), "a\u{1f}b");
    assert_eq!(one_str("$.t[{k=\"a\\u0001b\"}]"), "a\u{1}b");
    // only the lowercase writing of a control character without a short escape is canonical
    for bad in [
        "\\u001F", "\\u0008", "\\u0009", "\\u000a", "\\u000c", "\\u000d", "\\u0020", "\\u0101",
        "\\u1001", "\\u00zz", "\\u00", "\\u", "\\/",
        // a sign is no hexadecimal digit, though `from_str_radix` reads one
        "\\u00+1", "\\u00-1", "\\u00+a", "\\u0+01", "\\u00 1",
    ] {
        let r = p(&format!("$.t[{{k=\"a{bad}b\"}}]"));
        assert!(matches!(r, Err((codes::NONCANONICAL, _))), "{bad}: {r:?}");
    }
    assert_eq!(p("$.t[{k=\"a\\xb\"}]"), Err((codes::BAD_ESCAPE, Some(9))));
}

#[test]
fn the_text_may_end_anywhere_without_a_panic() {
    // the escape ends exactly at the end of the text: the string is unterminated, not a bad escape
    assert_eq!(p("$.t[{k=\"\\u0001"), Err((codes::SYNTAX, Some(14))));
    // a value, a string, a selector and a name that stop at the end of the text
    assert_eq!(p("$.t[{k=12"), Err((codes::SYNTAX, Some(9))));
    assert_eq!(p("$.t[{k=\"abc"), Err((codes::SYNTAX, Some(11))));
    assert_eq!(p("$.t[{k=\"abc\\"), Err((codes::SYNTAX, Some(12))));
    assert_eq!(p("$.t["), Err((codes::SYNTAX, Some(4))));
    assert_eq!(p("$.t[{"), Err((codes::EMPTY_NAME, Some(5))));
    assert_eq!(p("$.t[{k"), Err((codes::SYNTAX, Some(6))));
    assert_eq!(p("$.t[{k="), Err((codes::SYNTAX, Some(7))));
    assert_eq!(p("$.t[{k=1}"), Err((codes::SYNTAX, Some(9))));
    assert_eq!(p("$.t[-"), Err((codes::SYNTAX, Some(4))));
    assert_eq!(p("$.a\\"), Err((codes::BAD_ESCAPE, Some(3))));
    // an index selector, with and without a sign
    assert_eq!(p("$.t[0]"), Err((codes::INDEX_SELECTOR, Some(3))));
    assert_eq!(p("$.t[-1]"), Err((codes::INDEX_SELECTOR, Some(3))));
}

#[test]
fn an_integer_value_is_read_to_its_end() {
    let int = |text: &str| match p(text).unwrap().as_slice() {
        [Seg::Field(_), Seg::Item(c)] => c[0].value.clone(),
        other => panic!("{other:?}"),
    };
    assert_eq!(int("$.t[{k=7}]"), CompValue::Int(7));
    assert_eq!(int("$.t[{k=-7}]"), CompValue::Int(-7));
    assert_eq!(int("$.t[{k=0}]"), CompValue::Int(0));
    assert_eq!(
        int("$.t[{k=9007199254740993}]"),
        CompValue::Int(9_007_199_254_740_993)
    );
    assert_eq!(p("$.t[{k=+7}]"), Err((codes::NONCANONICAL, Some(7))));
    assert_eq!(p("$.t[{k=07}]"), Err((codes::NONCANONICAL, Some(7))));
    assert_eq!(p("$.t[{k=-0}]"), Err((codes::NONCANONICAL, Some(7))));
    assert_eq!(
        p("$.t[{k=9223372036854775808}]"),
        Err((codes::INTEGER_RANGE, Some(7)))
    );
    assert_eq!(p("$.t[{k=-}]"), Err((codes::SYNTAX, Some(7))));
    assert_eq!(p("$.t[{k=x}]"), Err((codes::SYNTAX, Some(7))));
}

#[test]
fn an_escaped_punctuation_character_in_a_name_and_a_u_escape_cut_short() {
    // every escapable character, written escaped inside a name, is part of it, and the reader moves on
    assert_eq!(
        p("$.a\\.b\\[c\\]d\\{e\\}f\\=g\\,h\\\\i").unwrap(),
        vec![Seg::Field("a.b[c]d{e}f=g,h\\i".into())]
    );
    assert_eq!(p("$.t[{k\\=x=\"v\"}]").unwrap().len(), 2);
    // a `\u` escape that the text stops in the middle of is a non-canonical escape, never an index out of bounds
    assert_eq!(p("$.t[{k=\"\\u"), Err((codes::NONCANONICAL, Some(8))));
    assert_eq!(p("$.t[{k=\"\\u0"), Err((codes::NONCANONICAL, Some(8))));
    assert_eq!(p("$.t[{k=\"\\u00"), Err((codes::NONCANONICAL, Some(8))));
    assert_eq!(p("$.t[{k=\"\\u000"), Err((codes::NONCANONICAL, Some(8))));
}
