//! The strict text of a logical path, ADR 0006: one canonical writing, parsed and formatted without ever guessing, so that
//! `format(parse(t)) == t` for every accepted text.
//!
//! ```text
//! path      = "$" { "." name | selector }       ; a selector directly follows a name
//! selector  = "[{" component { "," component } "}]"
//! component = name "=" ( string | integer )
//! ```
//!
//! The Rust peer of `go/pathtext`, checked against the same vectors (`fixtures/paths/lexical-vectors.json`, the lexical cases of
//! the Forms corpus). Lexical only: it knows no schema. Offsets are in characters.

/// Codes of the path grammar (Forms ADR 0006/0007).
pub mod codes {
    /// A syntax error.
    pub const SYNTAX: &str = "PATH_SYNTAX";
    /// A name is empty.
    pub const EMPTY_NAME: &str = "PATH_EMPTY_NAME";
    /// A backslash before a character that is not escapable.
    pub const BAD_ESCAPE: &str = "PATH_BAD_ESCAPE";
    /// An index selector such as `[0]`.
    pub const INDEX_SELECTOR: &str = "PATH_INDEX_SELECTOR";
    /// A component name repeats inside one selector.
    pub const DUPLICATE_COMPONENT: &str = "PATH_DUPLICATE_COMPONENT";
    /// A valid reading that is not the one canonical writing.
    pub const NONCANONICAL: &str = "PATH_NONCANONICAL";
    /// An integer outside signed 64 bits.
    pub const INTEGER_RANGE: &str = "PATH_INTEGER_RANGE";
    /// A key value type that has no encoding.
    pub const KEY_UNSUPPORTED: &str = "PATH_KEY_UNSUPPORTED";
}

/// The characters a backslash may precede, in names.
const ESCAPABLE: &str = "\\.[]{}=,";

/// The typed value of a key component.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum CompValue {
    /// A string.
    Str(String),
    /// An integer within signed 64 bits.
    Int(i64),
    /// An integer given as digits that may not fit 64 bits (only a formatter input).
    IntText(String),
    /// A type that has no encoding, by its name (for example `boolean`).
    Unsupported(String),
}

/// One key component of a list element selector.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Comp {
    /// The key field name.
    pub name: String,
    /// The typed value.
    pub value: CompValue,
}

/// A path segment: a field, or the selector of one list element.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Seg {
    /// A field.
    Field(String),
    /// The key components of one list element.
    Item(Vec<Comp>),
}

/// A refusal: its code and, when parsing, the character offset.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Error {
    /// The refusal code.
    pub code: &'static str,
    /// The character offset in the text; `None` when formatting.
    pub offset: Option<usize>,
}

/// An error at an offset.
fn at(code: &'static str, offset: usize) -> Error {
    Error {
        code,
        offset: Some(offset),
    }
}

/// An error without an offset (formatting).
fn bare(code: &'static str) -> Error {
    Error { code, offset: None }
}

/// Reads the canonical text of a path into segments; any other writing is refused.
///
/// # Errors
/// The code and the character offset of the first fault.
pub fn parse(text: &str) -> Result<Vec<Seg>, Error> {
    let r: Vec<char> = text.chars().collect();
    if r.first() != Some(&'$') {
        return Err(at(codes::SYNTAX, 0));
    }
    let mut segs = Vec::new();
    let mut after_name = false; // a selector may only directly follow a field name
    let mut i = 1;
    while i < r.len() {
        match r[i] {
            '.' => {
                let (name, next) = name(&r, i + 1, false)?;
                segs.push(Seg::Field(name));
                i = next;
                after_name = true;
            }
            '[' => {
                if !after_name {
                    return Err(at(codes::SYNTAX, i));
                }
                let (item, next) = selector(&r, i)?;
                segs.push(Seg::Item(item));
                i = next;
                after_name = false;
            }
            _ => return Err(at(codes::SYNTAX, i)),
        }
    }
    Ok(segs)
}

/// Reads a field name, or the name of a selector component; the character that ends it is not consumed.
fn name(r: &[char], start: usize, in_selector: bool) -> Result<(String, usize), Error> {
    let mut out = String::new();
    let mut i = start;
    while i < r.len() {
        let c = r[i];
        if c == '\\' {
            match r.get(i + 1) {
                Some(e) if ESCAPABLE.contains(*e) => {
                    out.push(*e);
                    i += 2;
                    continue;
                }
                _ => return Err(at(codes::BAD_ESCAPE, i)),
            }
        }
        if (c as u32) < 0x20 || (c as u32) == 0x7f {
            return Err(at(codes::SYNTAX, i));
        }
        if (!in_selector && (c == '.' || c == '[')) || (in_selector && c == '=') {
            break;
        }
        if ESCAPABLE.contains(c) {
            return Err(at(codes::SYNTAX, i));
        }
        out.push(c);
        i += 1;
    }
    if out.is_empty() {
        return Err(at(codes::EMPTY_NAME, start));
    }
    Ok((out, i))
}

/// Whether a character is an ASCII digit.
fn digit(c: char) -> bool {
    c.is_ascii_digit()
}

/// Reads one element selector starting at the `[` at index `at_i`.
fn selector(r: &[char], at_i: usize) -> Result<(Vec<Comp>, usize), Error> {
    let mut i = at_i + 1;
    if i < r.len() && (digit(r[i]) || (r[i] == '-' && r.get(i + 1).is_some_and(|c| digit(*c)))) {
        return Err(at(codes::INDEX_SELECTOR, at_i));
    }
    if r.get(i) != Some(&'{') {
        return Err(at(codes::SYNTAX, i));
    }
    i += 1;
    if r.get(i) == Some(&'}') {
        return Err(at(codes::SYNTAX, i));
    }
    let mut comps: Vec<Comp> = Vec::new();
    loop {
        let name_at = i;
        let (nm, next) = name(r, i, true)?;
        if comps.iter().any(|c| c.name == nm) {
            return Err(at(codes::DUPLICATE_COMPONENT, name_at));
        }
        if r.get(next) != Some(&'=') {
            return Err(at(codes::SYNTAX, next));
        }
        let (value, after) = value(r, next + 1)?;
        comps.push(Comp { name: nm, value });
        i = after;
        match r.get(i) {
            Some(',') => i += 1,
            Some('}') => {
                i += 1;
                if r.get(i) != Some(&']') {
                    return Err(at(codes::SYNTAX, i));
                }
                return Ok((comps, i + 1));
            }
            _ => return Err(at(codes::SYNTAX, i)),
        }
    }
}

/// Reads a quoted string or an integer starting at index `i`.
fn value(r: &[char], mut i: usize) -> Result<(CompValue, usize), Error> {
    match r.get(i) {
        None => Err(at(codes::SYNTAX, i)),
        Some('"') => {
            let (s, next) = string(r, i)?;
            Ok((CompValue::Str(s), next))
        }
        Some(c) if *c == '+' || *c == '-' || digit(*c) => {
            let start = i;
            if r[i] == '+' || r[i] == '-' {
                i += 1;
            }
            let digits = i;
            while i < r.len() && digit(r[i]) {
                i += 1;
            }
            if i == digits {
                return Err(at(codes::SYNTAX, start));
            }
            let tok: String = r[start..i].iter().collect();
            if !canonical_int(&tok) {
                return Err(at(codes::NONCANONICAL, start));
            }
            match tok.parse::<i64>() {
                Ok(n) => Ok((CompValue::Int(n), i)),
                Err(_) => Err(at(codes::INTEGER_RANGE, start)),
            }
        }
        Some(_) => Err(at(codes::SYNTAX, i)),
    }
}

/// Whether an integer token has its one writing: `0` or `-?[1-9][0-9]*`.
fn canonical_int(s: &str) -> bool {
    if s == "0" {
        return true;
    }
    let t = s.strip_prefix('-').unwrap_or(s);
    t.chars().next().is_some_and(|c| ('1'..='9').contains(&c))
        && t.chars().all(|c| c.is_ascii_digit())
}

/// Reads a double-quoted string starting at the quote at index `i`, accepting only the canonical writing.
fn string(r: &[char], mut i: usize) -> Result<(String, usize), Error> {
    let mut out = String::new();
    i += 1;
    while i < r.len() {
        let c = r[i];
        if c == '"' {
            return Ok((out, i + 1));
        }
        if c == '\\' {
            let Some(e) = r.get(i + 1) else {
                return Err(at(codes::SYNTAX, r.len()));
            };
            match e {
                '"' | '\\' => out.push(*e),
                'b' => out.push('\u{8}'),
                'f' => out.push('\u{c}'),
                'n' => out.push('\n'),
                'r' => out.push('\r'),
                't' => out.push('\t'),
                'u' => {
                    let Some(ch) = unicode(r, i) else {
                        return Err(at(codes::NONCANONICAL, i));
                    };
                    out.push(ch);
                    i += 4; // the common step below adds 2 more
                }
                '/' => return Err(at(codes::NONCANONICAL, i)),
                _ => return Err(at(codes::BAD_ESCAPE, i)),
            }
            i += 2;
            continue;
        }
        if (c as u32) < 0x20 {
            return Err(at(codes::SYNTAX, i));
        }
        out.push(c);
        i += 1;
    }
    Err(at(codes::SYNTAX, r.len()))
}

/// The `\u00xx` escape at index `i`: canonical only for a control character without a short escape, in lowercase hex.
fn unicode(r: &[char], i: usize) -> Option<char> {
    if i + 6 > r.len() || r[i + 2] != '0' || r[i + 3] != '0' {
        return None;
    }
    // two lowercase hexadecimal digits and nothing else: `from_str_radix` alone would accept a sign (`\u00+1`)
    let hex: String = r[i + 4..i + 6].iter().collect();
    if !hex.chars().all(|c| matches!(c, '0'..='9' | 'a'..='f')) {
        return None;
    }
    let v = u8::from_str_radix(&hex, 16).ok()?;
    if v >= 0x20 || matches!(v, 8 | 9 | 10 | 12 | 13) {
        return None;
    }
    Some(char::from(v))
}

/// Writes a name: non-empty, no control character, a backslash before every punctuation character.
fn name_text(n: &str) -> Result<String, Error> {
    if n.is_empty() {
        return Err(bare(codes::EMPTY_NAME));
    }
    let mut out = String::new();
    for c in n.chars() {
        if (c as u32) < 0x20 || (c as u32) == 0x7f {
            return Err(bare(codes::SYNTAX));
        }
        if ESCAPABLE.contains(c) {
            out.push('\\');
        }
        out.push(c);
    }
    Ok(out)
}

/// A string value with exactly one spelling.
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

/// Writes segments as the canonical text of a path.
///
/// # Errors
/// The code of the first fault (no offset).
pub fn format(segs: &[Seg]) -> Result<String, Error> {
    let mut out = String::from("$");
    for s in segs {
        match s {
            Seg::Field(f) => {
                out.push('.');
                out.push_str(&name_text(f)?);
            }
            Seg::Item(comps) => {
                if comps.is_empty() {
                    return Err(bare(codes::SYNTAX));
                }
                out.push_str("[{");
                let mut seen: Vec<&str> = Vec::new();
                for (k, c) in comps.iter().enumerate() {
                    let n = name_text(&c.name)?;
                    if seen.contains(&c.name.as_str()) {
                        return Err(bare(codes::DUPLICATE_COMPONENT));
                    }
                    seen.push(&c.name);
                    if k > 0 {
                        out.push(',');
                    }
                    out.push_str(&n);
                    out.push('=');
                    match &c.value {
                        CompValue::Str(v) => out.push_str(&quote(v)),
                        CompValue::Int(v) => out.push_str(&v.to_string()),
                        CompValue::IntText(_) => return Err(bare(codes::INTEGER_RANGE)),
                        CompValue::Unsupported(_) => return Err(bare(codes::KEY_UNSUPPORTED)),
                    }
                }
                out.push_str("}]");
            }
        }
    }
    Ok(out)
}
