//! Element identity of a keyed list, contract `cic-elemid/1` (`docs/ELEMENT-IDENTITY.md`): the identity of an element is the
//! canonical ADR 0006 selector text of its typed key components, e.g. `[{key="env"}]` or `[{name="nic-0",zone="eu"}]`.
//!
//! It is the Rust peer of `go/elemid`, checked against the same vectors (`fixtures/elemid/vectors.json`). It replaces, for
//! protocol 2, the legacy [`crate::collection::Collection::element_key`], whose `k=v` text conflates types, is not injective for
//! composite keys and renders a missing key as `<nil>`; the legacy code is untouched.
//!
//! The checks run in fixed phases over the whole list and the lowest phase present decides the code, so the result never depends
//! on the order of the elements.

use crate::reader::Value;

/// The contract name.
pub const CONTRACT: &str = "cic-elemid/1";

/// Refusal codes: the ADR 0006/0007 codes of the Forms library, kept as they are, plus `E_NUMERIC_PROFILE` of `cic-poc-numeric/1`.
pub mod codes {
    /// A key name is empty (phase 2).
    pub const EMPTY_NAME: &str = "PATH_EMPTY_NAME";
    /// A key name holds a control character (phase 2).
    pub const SYNTAX: &str = "PATH_SYNTAX";
    /// A key is declared with a type that has no encoding (phase 2).
    pub const KEY_UNSUPPORTED: &str = "PATH_KEY_UNSUPPORTED";
    /// An element is not an object (phase 3).
    pub const NOT_RECORD: &str = "UNSUPPORTED_SYNTAX";
    /// A key field is absent (phase 4).
    pub const KEY_MISSING: &str = "PATH_KEY_MISSING";
    /// A key is null (phase 5) or not of its declared type (phase 6).
    pub const KEY_TYPE: &str = "PATH_KEY_TYPE";
    /// An integer key is outside the PoC numeric profile (phase 7).
    pub const NUMERIC_PROFILE: &str = "E_NUMERIC_PROFILE";
    /// An integer key does not fit 64 bits (phase 7, without the PoC profile).
    pub const INTEGER_RANGE: &str = "PATH_INTEGER_RANGE";
    /// Two elements have the same identity (phase 9).
    pub const DUPLICATE: &str = "PATH_DUPLICATE_IDENTITY";
}

/// The check phase of a code: a lower phase wins, and inside a phase the smaller code.
fn phase(code: &str) -> u8 {
    match code {
        codes::EMPTY_NAME | codes::SYNTAX | codes::KEY_UNSUPPORTED => 2,
        codes::NOT_RECORD => 3,
        codes::KEY_MISSING => 4,
        codes::KEY_TYPE => 6,
        codes::NUMERIC_PROFILE | codes::INTEGER_RANGE => 7,
        _ => 9,
    }
}

/// The integer range of an integer key.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Profile {
    /// ADR 0006: signed 64 bits.
    Adr,
    /// `cic-poc-numeric/1`: plus or minus (2^53 - 1).
    PoC,
}

/// The largest magnitude of an integer under [`Profile::PoC`].
pub const POC_LIMIT: i64 = (1 << 53) - 1;

/// The declared type of a key component.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum KeyKind {
    /// A string key.
    String,
    /// An integer key.
    Integer,
    /// Any other declared type, as it was written: it has no encoding (`PATH_KEY_UNSUPPORTED`), and the plan digest binds the
    /// text.
    Other(String),
}

/// One key component of the schema's `item_key`, in the schema's order.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct KeySpec {
    /// The key field name.
    pub name: String,
    /// The declared type.
    pub kind: KeyKind,
}

/// The ADR 0006 name: non-empty, no control character, a backslash before every punctuation character.
fn name_text(n: &str) -> Result<String, &'static str> {
    if n.is_empty() {
        return Err(codes::EMPTY_NAME);
    }
    let mut out = String::with_capacity(n.len());
    for c in n.chars() {
        if (c as u32) < 0x20 || (c as u32) == 0x7f {
            return Err(codes::SYNTAX);
        }
        if "\\.[]{}=,".contains(c) {
            out.push('\\');
        }
        out.push(c);
    }
    Ok(out)
}

/// Says why a key declaration is not valid (`None` when it is): a name must be non-empty and free of control characters, a type must be
/// `string` or `integer`, and no name may be declared twice. It looks at the declaration only, never at a list, so that the validity of a
/// declaration does not depend on the data (an empty or a missing list included).
#[must_use]
pub fn check_declaration(keys: &[KeySpec]) -> Option<String> {
    let mut seen = std::collections::BTreeSet::new();
    for k in keys {
        if let Err(code) = name_text(&k.name) {
            return Some(format!("the key name {:?} is not valid ({code})", k.name));
        }
        if matches!(k.kind, KeyKind::Other(_)) {
            return Some(format!(
                "the key {:?} is declared with a type that has no encoding",
                k.name
            ));
        }
        if !seen.insert(k.name.as_str()) {
            return Some(format!("the key {:?} is declared twice", k.name));
        }
    }
    None
}

/// A string value with exactly one spelling (ADR 0006 "Values").
fn quote(s: &str) -> String {
    use std::fmt::Write;
    let mut out = String::from("\"");
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\u{8}' => out.push_str("\\b"),
            '\u{c}' => out.push_str("\\f"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if (c as u32) < 0x20 => {
                let _ = write!(out, "\\u{:04x}", c as u32);
            }
            c => out.push(c),
        }
    }
    out.push('"');
    out
}

/// The text of one key component of one element, or the code that refuses it.
fn component(k: &KeySpec, elem: &Value, p: Profile) -> Result<String, &'static str> {
    let nm = name_text(&k.name)?;
    if matches!(k.kind, KeyKind::Other(_)) {
        return Err(codes::KEY_UNSUPPORTED);
    }
    let Value::Map(m) = elem else {
        return Err(codes::NOT_RECORD);
    };
    let Some(v) = m.get(&k.name) else {
        return Err(codes::KEY_MISSING);
    };
    match (&k.kind, v) {
        (_, Value::Null) => Err(codes::KEY_TYPE),
        (KeyKind::String, Value::Str(s)) => Ok(format!("{nm}={}", quote(s))),
        (KeyKind::Integer, Value::Int(i)) => {
            if p == Profile::PoC && i128::from(*i).abs() > i128::from(POC_LIMIT) {
                Err(codes::NUMERIC_PROFILE)
            } else {
                Ok(format!("{nm}={i}"))
            }
        }
        // the reader keeps an integer beyond 64 bits as BigInt: it is outside both ranges
        (KeyKind::Integer, Value::BigInt(_)) => Err(if p == Profile::PoC {
            codes::NUMERIC_PROFILE
        } else {
            codes::INTEGER_RANGE
        }),
        _ => Err(codes::KEY_TYPE),
    }
}

/// The identity of every element of a keyed list, in element order, or the one code that refuses the list.
///
/// # Errors
/// The code of the lowest check phase present anywhere in the list (inside a phase, the smaller code), never a position-dependent one.
pub fn identities(
    keys: &[KeySpec],
    elems: &[Value],
    p: Profile,
) -> Result<Vec<String>, &'static str> {
    let mut found: Vec<&'static str> = Vec::new();
    let mut ids: Vec<Option<String>> = Vec::with_capacity(elems.len());
    for e in elems {
        let mut parts = Vec::with_capacity(keys.len());
        for k in keys {
            match component(k, e, p) {
                Ok(t) => parts.push(t),
                Err(c) => found.push(c),
            }
        }
        ids.push((parts.len() == keys.len()).then(|| format!("[{{{}}}]", parts.join(","))));
    }
    let mut seen = std::collections::HashSet::new();
    for id in ids.iter().flatten() {
        if !seen.insert(id.as_str()) {
            found.push(codes::DUPLICATE);
        }
    }
    if let Some(c) = found.into_iter().min_by_key(|c| (phase(c), *c)) {
        return Err(c);
    }
    Ok(ids.into_iter().flatten().collect())
}
