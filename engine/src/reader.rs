//! Strict document reading.
//!
//! # Provenance
//!
//! Extracted from `cic-object-model` (archived, rejected direction) as
//! `rust/src/value.rs`, the one file measured at zero model-specific
//! references. What changed on the way in: the rule identifiers. The original
//! raised `INV-013`, `INV-041`, `INV-042` and `INV-043` — invariants of a
//! specification that no longer holds. A rejection that cites a retired
//! invariant is a rejection nobody can look up, so they became this engine's
//! own `R-READ-*` rules. The behaviour is unchanged and the corpus proves it.
//!
//! An order-preserving YAML value.
//!
//! Why not use the parser's own value type directly: canonical output is
//! member-ordered, so insertion order has to survive parsing, and mapping keys
//! are always strings. A small owned type makes
//! both properties structural instead of something every call site remembers.
//!
//! `Map` is a `Vec` of pairs rather than a hash map. The corpus never has
//! mappings large enough for lookup cost to matter, and a `Vec` keeps order
//! without a second dependency.
//!
//! # Duplicate keys are refused, in the same pass
//!
//! `a: 1` followed by `a: 2` in one mapping does not reach the tree builder as
//! two entries: the composer resolves it to `{a: 2}`, last wins, silently. A
//! check after composition would therefore be unreachable code claiming a
//! guarantee it cannot make.
//!
//! It was left at that for one commit, on the reasoning that the Go
//! implementation behaved the same way and the specification said nothing, so
//! the two at least agreed. **That reasoning was wrong and it was never
//! measured.** Go rejects the document outright — `mapping key "a" already
//! defined at line 1` — which means the two implementations disagreed on real
//! input, in a structure whose stated purpose is unique addressing, and
//! the corpus could not see it because no vector contains a duplicate.
//!
//! Finding that is what a second implementation is FOR. Go's behaviour is the
//! right one, so the scan below refuses duplicates too, at the event level
//! where both keys are still visible.
//!
//! # Anchors and aliases are refused, before a tree exists
//!
//! An alias is not part of the schema language or the authoring format, and
//! leaving it to the tree builder is not an option. Measured on this parser:
//!
//! ```text
//! 393 bytes of nested aliases -> 12,345,678 nodes, 2.7 seconds
//! ```
//!
//! That is a ~31,000x amplification on input this library treats as untrusted,
//! and it happens during COMPOSITION — by the time a value reaches the code
//! below, the memory is already spent, so no budget checked here can help.
//!
//! So the document is scanned as an event stream first. Scanning is linear in
//! the input's own size and never expands an alias, so an `Alias` event can be
//! refused for the price of reading the bytes once.

use crate::canonical::{float_rational, over_digit_limit};
use crate::conformance::rat_from_string;
use crate::error::{code, Error, Result, Stage};
use saphyr::{Scalar, Yaml, YamlLoader};
use saphyr_parser::{Event, Parser, ScalarStyle, Tag};
use std::borrow::Cow;
use std::collections::HashSet;

/// The generic, schema-independent value tree the reader produces and the
/// rest of the engine works on: JSON's data model (null, bool, number,
/// string, array, object), with numbers split into `Int`/`BigInt`/`Float`
/// so no integer literal ever loses precision on the way to
/// canonicalization.
#[derive(Debug, Clone, PartialEq)]
pub enum Value {
    Null,
    Bool(bool),
    Int(i64),
    /// A base-10 integer literal that does not fit in `i64` — section A3's
    /// "exact-digit rendering, `big.Int`-equivalent" requirement for a case
    /// `i64` cannot hold. Holds the literal's digits **validated but not yet
    /// normalized** (sign folding, leading-zero stripping, `-0` -> `0` all
    /// happen at canonicalization, mirroring how `Float`'s `-0.0` is only
    /// folded when written, not at parse time) — guaranteed to be an
    /// optional `+`/`-` followed by one or more ASCII digits, nothing else.
    ///
    /// # Provenance
    /// Added after a review on PR #19 found that `saphyr`, this reader's
    /// YAML parser, silently demotes an integer literal beyond `i64` range
    /// to a lossy `f64` *before* canonicalization ever sees it — verified
    /// empirically (`9223372036854775808` parsed to
    /// `FloatingPoint(9.223372036854776e18)`, not an error, not kept exact).
    /// Go's own pipeline does not have this gap: `core/nexus/iac/number.go`
    /// parses the literal's own text through `math/big.Int`, independent of
    /// any native integer type's width. This variant closes the same gap in
    /// Rust, parsing the raw scalar text directly (via `saphyr`'s own
    /// `early_parse(false)` loader mode) rather than trusting `saphyr`'s
    /// default eager resolution to i64/f64.
    BigInt(BigIntValue),
    Float(f64),
    /// A literal with a fraction or an exponent whose decimal value its `f64` does not hold, or which is longer than
    /// [`MAX_NUMBER_DIGITS`](crate::canonical::MAX_NUMBER_DIGITS). Written and `exact`-compared as the float; compared
    /// `numeric`ally by its text; never an element identity.
    Decimal(DecimalValue),
    Str(String),
    Seq(Vec<Value>),
    Map(Map),
}

/// An integer literal that does not fit in `i64`, as its validated text: an
/// optional `+`/`-` followed by one or more ASCII digits, nothing else.
///
/// The field is private and [`BigIntValue::try_new`] is the only way in
/// (besides the reader, which goes through it), so every `BigIntValue` that
/// exists satisfies the invariant the canonicalizer relies on -- it is not a
/// convention a caller can break. Sign folding, leading-zero stripping and
/// `-0` -> `0` still happen at canonicalization ([`BigIntValue::canonical`]).
///
/// The value cannot be built around the check:
///
/// ```compile_fail
/// use cic_primitive_engine::reader::{BigIntValue, Value};
/// let _ = Value::BigInt(BigIntValue("not-a-number".to_string()));
/// ```
///
/// ```
/// use cic_primitive_engine::reader::{BigIntValue, Value};
/// assert!(BigIntValue::try_new("not-a-number").is_err());
/// let big = BigIntValue::try_new("9223372036854775808").unwrap();
/// let _ = Value::BigInt(big);
/// ```
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BigIntValue(String);

impl BigIntValue {
    /// # Errors
    /// `E_MALFORMED_VALUE` (`R-VALUE-BIGINT-DIGITS`) unless `s` is an
    /// optional sign followed by one or more ASCII digits.
    pub fn try_new(s: impl Into<String>) -> Result<Self> {
        let s = s.into();
        let digits = s.strip_prefix(['+', '-']).unwrap_or(&s);
        if digits.is_empty() || !digits.bytes().all(|b| b.is_ascii_digit()) {
            return Err(Error::new(
                code::MALFORMED_VALUE,
                "R-VALUE-BIGINT-DIGITS",
                Stage::Read,
                "$",
                format!("{s:?} is not an optional sign followed by ASCII digits"),
            ));
        }
        Ok(Self(s))
    }

    /// The validated text, exactly as given (not yet normalized).
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.0
    }

    /// A3's normal form, ported from `cic-canonical`'s own `canonical_integer`
    /// (not imported as a dependency): sign folded, leading zeros stripped,
    /// `-0`/`+0` -> `0` -- the same normalization Go's `number.go` applies
    /// via `big.Int.SetString(s, 10).String()`, verified empirically against
    /// it (`"000000123"` -> `"123"`, `"-00000123"` -> `"-123"`, `"-0"`/`"+0"`
    /// -> `"0"`). Infallible because the text is a digit run by construction.
    #[must_use]
    pub fn canonical(&self) -> String {
        let (neg, digits) = match self.0.strip_prefix('-') {
            Some(rest) => (true, rest),
            None => (false, self.0.strip_prefix('+').unwrap_or(&self.0)),
        };
        let magnitude = digits.trim_start_matches('0');
        if magnitude.is_empty() {
            "0".to_string() // all zeros, including "-0"/"+0"
        } else if neg {
            format!("-{magnitude}")
        } else {
            magnitude.to_string()
        }
    }
}

/// An insertion-ordered string-keyed mapping whose keys are unique.
///
/// The storage is private: a `Map` is built by the reader, by
/// [`Map::from_pairs`] (which refuses a repeated key) or by [`Map::insert`]
/// (which replaces), so no `Map` outside this crate can hold the same key
/// twice -- the canonicalizer and the comparators rely on that.
///
/// ```compile_fail
/// use cic_primitive_engine::reader::{Map, Value};
/// let _ = Map(vec![("x".to_string(), Value::Int(1)), ("x".to_string(), Value::Int(2))]);
/// ```
///
/// ```
/// use cic_primitive_engine::reader::{Map, Value};
/// let pairs = vec![("x".to_string(), Value::Int(1)), ("x".to_string(), Value::Int(2))];
/// assert!(Map::from_pairs(pairs).is_err());
/// ```
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Map(Vec<(String, Value)>);

impl Map {
    /// An empty map.
    #[must_use]
    pub fn new() -> Self {
        Self::default()
    }

    /// Build a map from pairs, keeping their order.
    ///
    /// # Errors
    /// `E_MALFORMED_VALUE` (`R-VALUE-UNIQUE-KEYS`) if a key occurs twice.
    pub fn from_pairs(pairs: impl IntoIterator<Item = (String, Value)>) -> Result<Self> {
        let pairs: Vec<(String, Value)> = pairs.into_iter().collect();
        let mut seen = HashSet::with_capacity(pairs.len());
        for (k, _) in &pairs {
            if !seen.insert(k.as_str()) {
                return Err(Error::new(
                    code::MALFORMED_VALUE,
                    "R-VALUE-UNIQUE-KEYS",
                    Stage::Read,
                    format!("$.{k}"),
                    format!("the key {k:?} occurs more than once"),
                ));
            }
        }
        Ok(Self(pairs))
    }

    /// The value stored under `k`, if any (linear scan).
    #[must_use]
    pub fn get(&self, k: &str) -> Option<&Value> {
        self.0.iter().find(|(key, _)| key == k).map(|(_, v)| v)
    }
    /// Mutable access to the value under `k`, if any; the key itself
    /// cannot be changed, so uniqueness is preserved.
    #[must_use]
    pub fn get_mut(&mut self, k: &str) -> Option<&mut Value> {
        self.0.iter_mut().find(|(key, _)| key == k).map(|(_, v)| v)
    }
    /// Whether `k` is a key of this map.
    #[must_use]
    pub fn contains(&self, k: &str) -> bool {
        self.get(k).is_some()
    }
    /// Append a key the caller knows is new, without the replace-or-append
    /// search `insert` does.
    ///
    /// Crate-private: "known to be new" is the caller's claim, and it is
    /// checked here in every build profile (`assert!`, not `debug_assert!`),
    /// so a wrong claim stops at the call instead of leaving a `Map` with a
    /// repeated key. The check is linear per call, which is why the reader --
    /// the one caller that can see arbitrarily many untrusted keys -- builds
    /// through [`Map::from_pairs`] instead. Remaining callers add a handful of
    /// literal keys.
    pub(crate) fn push(&mut self, k: impl Into<String>, v: Value) {
        let k = k.into();
        assert!(!self.contains(&k), "Map::push with an existing key {k:?}");
        self.0.push((k, v));
    }

    /// Sets `k` to `v`: replaces the value in place (keeping the key's
    /// position) if `k` exists, appends it otherwise. Never creates a
    /// repeated key.
    pub fn insert(&mut self, k: impl Into<String>, v: Value) {
        let k = k.into();
        if let Some(slot) = self.0.iter_mut().find(|(key, _)| *key == k) {
            slot.1 = v;
        } else {
            self.0.push((k, v));
        }
    }
    /// The entries in insertion order.
    pub fn iter(&self) -> impl Iterator<Item = (&str, &Value)> {
        self.0.iter().map(|(k, v)| (k.as_str(), v))
    }
    /// The keys in insertion order.
    #[must_use]
    pub fn keys(&self) -> Vec<&str> {
        self.0.iter().map(|(k, _)| k.as_str()).collect()
    }
    /// The number of entries.
    #[must_use]
    pub fn len(&self) -> usize {
        self.0.len()
    }
    /// Whether the map has no entries.
    #[must_use]
    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }
}

impl IntoIterator for Map {
    type Item = (String, Value);
    type IntoIter = std::vec::IntoIter<(String, Value)>;
    fn into_iter(self) -> Self::IntoIter {
        self.0.into_iter()
    }
}

impl Value {
    /// The mapping, if this is a `Map`.
    #[must_use]
    pub fn as_map(&self) -> Option<&Map> {
        match self {
            Value::Map(m) => Some(m),
            _ => None,
        }
    }
    /// The elements, if this is a `Seq`.
    #[must_use]
    pub fn as_seq(&self) -> Option<&[Value]> {
        match self {
            Value::Seq(s) => Some(s),
            _ => None,
        }
    }
    /// The text, if this is a `Str` (no conversion from other scalars).
    #[must_use]
    pub fn as_str(&self) -> Option<&str> {
        match self {
            Value::Str(s) => Some(s),
            _ => None,
        }
    }
    /// The scalar rendering used in messages and in `shape.type`.
    #[must_use]
    pub fn to_plain_string(&self) -> String {
        match self {
            Value::Null => "null".into(),
            Value::Bool(b) => b.to_string(),
            Value::Int(i) => i.to_string(),
            Value::BigInt(n) => n.as_str().to_string(),
            Value::Float(f) => f.to_string(),
            Value::Decimal(d) => d.value().to_string(),
            Value::Str(s) => s.clone(),
            Value::Seq(_) => "<sequence>".into(),
            Value::Map(_) => "<mapping>".into(),
        }
    }
}

/// Parse a YAML document.
///
/// `stage` and `path` are carried in because the same malformed-input failure
/// is raised from three different stages and each has to name its own.
///
/// # Errors
/// Returns `E_MALFORMED_DOCUMENT` when the bytes are not UTF-8, not YAML, use a
/// construct this model does not read, or carry a non-string mapping key.
pub fn parse(data: &[u8], stage: Stage, path: &str, what: &str) -> Result<Value> {
    let text = std::str::from_utf8(data).map_err(|e| {
        Error::new(
            code::MALFORMED_DOCUMENT,
            "R-READ-WELL-FORMED",
            stage,
            path,
            format!("{what} is not valid UTF-8: {e}"),
        )
    })?;

    scan_input(text, stage, path, what)?;

    // `early_parse(false)`: scalars stay as `Yaml::Representation` (the raw
    // literal text), instead of `saphyr` eagerly resolving them to
    // `Integer(i64)`/`FloatingPoint(f64)` right here. Resolution happens
    // below, in `convert`/`resolve_scalar`, so a base-10 integer literal
    // beyond `i64` range can be kept exact (`Value::BigInt`) instead of
    // silently losing precision through `saphyr`'s own `i64`/`f64`
    // fallback -- see `Value::BigInt`'s own doc comment for why this
    // matters and how it was found.
    let mut parser = Parser::new_from_str(text);
    let mut loader = YamlLoader::<Yaml>::default();
    loader.early_parse(false);
    parser.load(&mut loader, true).map_err(|e| {
        Error::new(
            code::MALFORMED_DOCUMENT,
            "R-READ-WELL-FORMED",
            stage,
            path,
            format!("{what} is not valid YAML: {e}"),
        )
    })?;
    let docs = loader.into_documents();

    // One document per composition. A second one used to be dropped
    // silently by taking `.next()`, so validation authenticated a PREFIX of the
    // supplied bytes: `-validate` printed `valid` for a file whose second
    // document was never looked at, while a consumer reading the same bytes
    // with a multi-document loader saw both. That is a parser-differential, and
    // the half that was checked is not the half a reader might act on.
    if docs.len() > 1 {
        return Err(Error::new(
            code::MALFORMED_DOCUMENT,
            "R-READ-SINGLE-DOCUMENT",
            stage,
            path,
            format!(
                "{what} contains {} YAML documents; an object is exactly one",
                docs.len()
            ),
        ));
    }

    // An empty document is the empty mapping. `{}`, an empty file and a file
    // holding only a `---` marker are the same input as far as this model is
    // concerned, and the corpus contains more than one of them. A bare `---`
    // parses as null rather than as no document at all, so both are folded here
    // -- now checked AFTER resolving (`Representation("~", ...)` isn't
    // literally `Value::Null` until `resolve_scalar` runs), not before.
    let Some(doc) = docs.into_iter().next() else {
        return Ok(Value::Map(Map::default()));
    };
    let value = convert(&doc, stage, path, what)?;
    if matches!(value, Value::Null) {
        return Ok(Value::Map(Map::default()));
    }
    Ok(value)
}

/// Scan the document as an event stream and refuse what the composer would
/// otherwise silently absorb.
///
/// Two things are only visible here. An **alias**, because composing one is
/// where a few hundred bytes become millions of nodes — by the time a value
/// reaches the tree builder the memory is already spent. And a **duplicate
/// key**, because the composer resolves it to one entry before anything
/// downstream can count them.
///
/// Scanning is linear in the input's own size and expands nothing, so both cost
/// one read of the bytes.
fn scan_input(text: &str, stage: Stage, path: &str, what: &str) -> Result<()> {
    // The invariant is the rule the document broke, not the stage's generic
    // one: INV-041 for a duplicate key, INV-042 for an alias, INV-013 only for
    // a document the parser could not read at all.
    let refuse = |invariant: &'static str, detail: String| {
        Error::new(code::MALFORMED_DOCUMENT, invariant, stage, path, detail)
    };

    let mut stack: Vec<Frame> = Vec::new();

    for event in Parser::new_from_str(text) {
        let (event, _) = event.map_err(|e| {
            refuse(
                "R-READ-WELL-FORMED",
                format!("{what} is not valid YAML: {e}"),
            )
        })?;
        match event {
            Event::Alias(_) => {
                return Err(refuse(
                    "R-READ-ALIAS",
                    format!(
                        "{what} uses a YAML anchor or alias; neither is part of the \
                         format, and expanding an alias can turn a few hundred bytes \
                         into millions of nodes"
                    ),
                ))
            }
            Event::MappingStart(..) => {
                consume_value(&mut stack);
                stack.push(Frame {
                    keys: HashSet::new(),
                    expecting_key: true,
                    is_mapping: true,
                });
            }
            Event::SequenceStart(..) => {
                consume_value(&mut stack);
                stack.push(Frame {
                    keys: HashSet::new(),
                    expecting_key: false,
                    is_mapping: false,
                });
            }
            Event::MappingEnd | Event::SequenceEnd => {
                stack.pop();
            }
            Event::Scalar(value, ..) => {
                let key = match stack.last_mut() {
                    Some(f) if f.is_mapping && f.expecting_key => {
                        f.expecting_key = false;
                        Some(value.to_string())
                    }
                    Some(f) if f.is_mapping => {
                        f.expecting_key = true;
                        None
                    }
                    _ => None,
                };
                if let Some(k) = key {
                    let frame = stack.last_mut().expect("the frame is still open");
                    if frame.keys.contains(&k) {
                        return Err(refuse(
                            "R-READ-DUPLICATE-KEY",
                            format!(
                                "{what} declares `{k}` twice in one mapping; the same \
                                 name at different addresses is legal, one address \
                                 written twice is not"
                            ),
                        ));
                    }
                    frame.keys.insert(k);
                }
            }
            _ => {}
        }
    }
    Ok(())
}

/// One frame per open collection: the keys seen so far, and whether the next
/// scalar in it is a key or a value. Sequences push a frame too, so a mapping
/// nested inside one does not inherit its parent's key set.
struct Frame {
    /// A set, not a `Vec`.
    ///
    /// This was a `Vec<String>` with a `contains` before every push, which is
    /// `n(n-1)/2` string comparisons for a flat mapping of n keys — quadratic,
    /// under a comment claiming the scan is linear in the input's own size.
    /// Measured on the `Vec`: 10k keys 1.0s, 20k 2.9s, 40k 11.6s for 389 KB.
    /// Cheap to write, expensive to read, which is the shape of every
    /// amplification finding in this file.
    keys: HashSet<String>,
    expecting_key: bool,
    is_mapping: bool,
}

/// A composite appearing where a mapping expects a value moves the frame on to
/// the next key.
fn consume_value(stack: &mut [Frame]) {
    if let Some(f) = stack.last_mut() {
        if f.is_mapping && !f.expecting_key {
            f.expecting_key = true;
        }
    }
}

/// Converts a `saphyr` node (loaded with `early_parse(false)`, so scalars
/// arrive as raw representations) into a [`Value`], recursively. Refuses
/// non-string mapping keys (`R-READ-KEY-TYPE`), a repeated key
/// (`R-READ-DUPLICATE-KEY`) and anything that is not a plain tree of core
/// scalars, sequences and mappings (`R-READ-TREE-ONLY`), all as
/// `E_MALFORMED_DOCUMENT` at `stage`/`path`.
fn convert(y: &Yaml, stage: Stage, path: &str, what: &str) -> Result<Value> {
    match y {
        Yaml::Representation(text, style, tag) => {
            resolve_scalar(text, *style, tag.as_ref(), stage, path, what)
        }
        Yaml::Sequence(items) => Ok(Value::Seq(
            items
                .iter()
                .map(|i| convert(i, stage, path, what))
                .collect::<Result<Vec<_>>>()?,
        )),
        Yaml::Mapping(m) => {
            let mut pairs: Vec<(String, Value)> = Vec::with_capacity(m.len());
            for (k, v) in m {
                // Non-string keys are refused rather than stringified. YAML
                // allows `1:` and `true:`, and coercing them would let two
                // distinct keys collapse into one name — a silent collision in
                // a structure whose whole purpose is unique addressing.
                // Resolved the same way any other scalar is (early_parse is
                // off for keys too, same as values), then checked for the
                // String outcome specifically.
                let Yaml::Representation(key_text, key_style, key_tag) = k else {
                    return Err(Error::new(
                        code::MALFORMED_DOCUMENT,
                        "R-READ-KEY-TYPE",
                        stage,
                        path,
                        format!("{what} has a non-string mapping key; node names are strings"),
                    ));
                };
                let Value::Str(key) =
                    resolve_scalar(key_text, *key_style, key_tag.as_ref(), stage, path, what)?
                else {
                    return Err(Error::new(
                        code::MALFORMED_DOCUMENT,
                        "R-READ-KEY-TYPE",
                        stage,
                        path,
                        format!("{what} has a non-string mapping key; node names are strings"),
                    ));
                };
                pairs.push((key, convert(v, stage, path, what)?));
            }
            // `scan_input` has already refused every spelling of a repeated
            // key (plain/quoted/escaped/flow/explicit/tagged), and saphyr's own
            // mapping type cannot hold one, so this check does not fire today.
            // It is here so the uniqueness of a `Map` the reader hands out
            // rests on the type's own constructor in every build profile, not
            // on that scan plus a debug-only assertion. Linear, unlike a
            // per-key `contains`.
            let map = Map::from_pairs(pairs).map_err(|e| {
                Error::new(
                    code::MALFORMED_DOCUMENT,
                    "R-READ-DUPLICATE-KEY",
                    stage,
                    path,
                    format!("{what}: {}", e.detail),
                )
            })?;
            Ok(Value::Map(map))
        }
        // Aliases are already refused at the event-scan stage. A tagged
        // mapping/sequence (a custom, non-core-schema tag — `Yaml::Tagged`)
        // and anything else not covered above are not part of the schema
        // language or the authoring format. Refusing them keeps the input
        // a tree.
        _ => Err(Error::new(
            code::MALFORMED_DOCUMENT,
            "R-READ-TREE-ONLY",
            stage,
            path,
            format!(
                "{what} uses a YAML construct this model does not read (alias, tag or bad value)"
            ),
        )),
    }
}

/// Resolves a `Yaml::Representation` scalar's raw text into a [`Value`].
///
/// Handles, locally, the one case this reader cannot delegate to `saphyr`'s
/// own resolution without losing precision: an untagged, `Plain`-style,
/// base-10 integer literal beyond `i64` range (A3, see `Value::BigInt`).
/// Everything else — `null`/`true`/`false`, floats, `0x`/`0o` integers,
/// quoted and plain strings, and any explicitly-tagged scalar — is
/// delegated to `Scalar::parse_from_cow_and_metadata`, exactly what
/// `early_parse(true)` (this crate's previous, default loading mode) would
/// have done.
fn resolve_scalar(
    text: &str,
    style: ScalarStyle,
    tag: Option<&Cow<'_, Tag>>,
    stage: Stage,
    path: &str,
    what: &str,
) -> Result<Value> {
    let refuse = || {
        Error::new(
            code::MALFORMED_DOCUMENT,
            "R-READ-TREE-ONLY",
            stage,
            path,
            format!(
                "{what} uses a YAML construct this model does not read (alias, tag or bad value)"
            ),
        )
    };

    // A custom (non-core-schema) tag on a scalar hits the same rule a
    // custom-tagged mapping/sequence does in `convert` — tags are not part
    // of the schema language.
    if let Some(t) = tag {
        if !t.is_yaml_core_schema() {
            return Err(refuse());
        }
    }

    // The A3 carve-out. `9223372036854775808` and `!!int 9223372036854775808`
    // assert the same semantic type — integer — so both get the same exact-
    // precision treatment; only `Plain` style qualifies (quoted is always a
    // string), and only an untagged scalar or an explicit core-schema `int`
    // tag (not `str`/`bool`/`float`/`null`, and not a custom tag, which is
    // already refused above).
    //
    // Review-caught on PR #19 (verified before fixing, not taken on faith):
    // the earlier, untagged-only version did NOT actually let an overflowing
    // `!!int` fall through to a silent lossy float — `Scalar::
    // parse_from_cow_and_metadata`'s own "int" arm is `v.parse::<i64>().ok()`,
    // which is `None` on overflow, so it was already refused via
    // R-READ-TREE-ONLY, not silently wrong. But refusing a legitimately
    // huge, explicitly-tagged integer while accepting the identical
    // untagged literal was still a real, narrower inconsistency — the same
    // semantic type should not depend on how it was spelled. Widened to
    // close that, not because the feared silent-loss path existed.
    let is_plain_number_tag = match tag {
        None => true,
        Some(t) => t.is_yaml_core_schema() && t.suffix == "int",
    };
    if style == ScalarStyle::Plain && is_plain_number_tag {
        if let Some(digits) = base10_integer_literal(text) {
            return Ok(match digits.parse::<i64>() {
                Ok(i) => Value::Int(i),
                Err(_) => Value::BigInt(BigIntValue::try_new(digits)?),
            });
        }
    }

    match Scalar::parse_from_cow_and_metadata(Cow::Borrowed(text), style, tag) {
        // Only here is the written number still at hand: the value alone cannot tell an underflow from a zero.
        Some(scalar) => match convert_scalar(&scalar) {
            Value::Float(f) if f == 0.0 && non_zero_significand(text) => Err(Error::new(
                code::MALFORMED_DOCUMENT,
                "R-READ-NUMBER-UNDERFLOW",
                stage,
                path,
                format!("{what} holds a number that is not zero and reads as zero"),
            )),
            Value::Float(f) if f.is_finite() && !held_exactly(text, f) => {
                Ok(Value::Decimal(DecimalValue {
                    text: text.to_string(),
                    value: f,
                }))
            }
            value => Ok(value),
        },
        None => Err(refuse()),
    }
}

/// A number literal its `f64` does not hold: the text as written and the float it reads as.
#[derive(Debug, Clone, PartialEq)]
pub struct DecimalValue {
    text: String,
    value: f64,
}

impl DecimalValue {
    /// The literal as written.
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.text
    }
    /// The float the literal reads as.
    #[must_use]
    pub fn value(&self) -> f64 {
        self.value
    }
}

/// Whether the decimal value of a literal is that of the shortest text of the float it reads as. A literal over the digit
/// limit is not converted, and is not held.
fn held_exactly(text: &str, f: f64) -> bool {
    !over_digit_limit(text) && (f == 0.0 || rat_from_string(text) == float_rational(f))
}

/// Whether a decimal literal has a non-zero digit before its exponent.
fn non_zero_significand(text: &str) -> bool {
    text.split(['e', 'E'])
        .next()
        .is_some_and(|m| m.bytes().any(|b| (b'1'..=b'9').contains(&b)))
}

/// Whether `s` is shaped like a base-10 integer literal: an optional
/// leading `+`/`-`, then one or more ASCII digits, nothing else — the same
/// shape `cic-canonical`'s own `canonical_integer` (and Go's
/// `big.Int.SetString(s, 10)`) accepts. Returns `s` itself, unchanged
/// (sign and leading zeros included) — validated, not normalized;
/// normalization is canonicalization's job (A3), mirroring how a float's
/// `-0.0` is only folded to `0` when written, not at parse time.
fn base10_integer_literal(s: &str) -> Option<&str> {
    let digits = s.strip_prefix(['+', '-']).unwrap_or(s);
    (!digits.is_empty() && digits.bytes().all(|b| b.is_ascii_digit())).then_some(s)
}

/// Maps an already-resolved `saphyr` scalar onto the matching [`Value`]
/// variant, one-to-one.
fn convert_scalar(s: &Scalar) -> Value {
    match s {
        Scalar::Null => Value::Null,
        Scalar::Boolean(b) => Value::Bool(*b),
        Scalar::Integer(i) => Value::Int(*i),
        Scalar::FloatingPoint(f) => Value::Float(f.into_inner()),
        Scalar::String(s) => Value::Str(s.to_string()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parse_doc(yaml: &str) -> Value {
        parse(yaml.as_bytes(), Stage::Read, "$", "document")
            .unwrap_or_else(|e| panic!("{yaml:?}: {e}"))
    }

    // Review-caught gap (PR #19): saphyr itself, not just a hypothetical
    // misuse, silently demotes a base-10 integer literal beyond i64 range
    // to a lossy f64 before this reader's old code ever saw it -- verified
    // empirically (9223372036854775808 resolved to
    // FloatingPoint(9.223372036854776e18)). These vectors are exactly the
    // ones the review named: the i64 boundary on both sides, the f64
    // 53-bit mantissa boundary (already exact either way), zero/sign/
    // leading-zero normalization inputs, and a genuinely large value no
    // machine integer could ever hold.
    #[test]
    fn large_integer_literals_keep_exact_precision() {
        let cases: &[(&str, Value)] = &[
            ("9223372036854775807", Value::Int(9_223_372_036_854_775_807)),
            (
                "9223372036854775808",
                Value::BigInt(BigIntValue::try_new("9223372036854775808").unwrap()),
            ),
            (
                "9223372036854775809",
                Value::BigInt(BigIntValue::try_new("9223372036854775809").unwrap()),
            ),
            (
                "-9223372036854775808",
                Value::Int(-9_223_372_036_854_775_808),
            ),
            (
                "-9223372036854775809",
                Value::BigInt(BigIntValue::try_new("-9223372036854775809").unwrap()),
            ),
            ("9007199254740992", Value::Int(9_007_199_254_740_992)),
            ("9007199254740993", Value::Int(9_007_199_254_740_993)),
            ("000000123", Value::Int(123)),
            ("-00000123", Value::Int(-123)),
            ("0", Value::Int(0)),
            ("-0", Value::Int(0)),
            (
                "1234567890123456789012345678901234567890",
                Value::BigInt(
                    BigIntValue::try_new("1234567890123456789012345678901234567890").unwrap(),
                ),
            ),
        ];
        for (literal, want) in cases {
            let doc = parse_doc(&format!("v: {literal}"));
            let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
            assert_eq!(got, want, "literal {literal:?}");
        }
    }

    // A quoted integer-shaped literal is a string per YAML's own semantics
    // (ScalarStyle::DoubleQuoted/SingleQuoted), regardless of digit shape --
    // the A3 carve-out must not override that.
    #[test]
    fn quoted_large_integer_is_a_string_not_bigint() {
        let doc = parse_doc("v: \"9223372036854775808\"");
        let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
        assert_eq!(got, &Value::Str("9223372036854775808".to_string()));
    }

    // Hex/octal integers are out of this fix's scope, same as Go's own
    // big.Int.SetString(s, 10) (base 10 only) -- unchanged from before,
    // named here so a future reader doesn't assume this was covered.
    #[test]
    fn hex_integer_still_resolves_via_saphyr_unchanged() {
        let doc = parse_doc("v: 0x1A");
        let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
        assert_eq!(got, &Value::Int(26));
    }

    // Review-caught gap (PR #19, second pass): an explicitly-tagged
    // `!!int` asserts the same semantic type as a bare integer literal, so
    // an overflowing one must get the same BigInt treatment, not a
    // rejection. (Verified first, against saphyr's own
    // Scalar::parse_from_cow_and_metadata, that the earlier, untagged-only
    // version did not actually leak this to a silent lossy float -- its
    // "int" tag arm is infallible-or-None, so it was refused, not wrong.
    // Widened anyway, because "refused" and "untagged" shouldn't disagree
    // about what the same literal means.)
    #[test]
    fn explicitly_tagged_int_also_keeps_exact_precision() {
        let doc = parse_doc("v: !!int 9223372036854775808");
        let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
        assert_eq!(
            got,
            &Value::BigInt(BigIntValue::try_new("9223372036854775808").unwrap())
        );

        let doc = parse_doc("v: !!int 123");
        let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
        assert_eq!(got, &Value::Int(123));
    }

    // A non-"int" core-schema tag, or a custom tag, must NOT be swept into
    // the integer carve-out just because its text happens to look numeric.
    #[test]
    fn non_int_tags_are_not_treated_as_integers() {
        let doc = parse_doc("v: !!str 123");
        let got = doc.as_map().and_then(|m| m.get("v")).expect("key `v`");
        assert_eq!(got, &Value::Str("123".to_string()));

        let err = parse(b"v: !custom 123", Stage::Read, "$", "document")
            .expect_err("custom tags are refused");
        assert_eq!(err.rule, "R-READ-TREE-ONLY");
    }

    // The existing conformance/reader/ vectors only check accept/reject,
    // not the resulting tree -- re-verified here that ordinary documents
    #[test]
    #[should_panic(expected = "Map::push with an existing key")]
    fn push_refuses_a_repeated_key_in_every_profile() {
        let mut m = Map::default();
        m.push("a", Value::Int(1));
        m.push("a", Value::Int(2));
    }

    // still parse to the exact same Value shape as before this rewrite.
    #[test]
    fn ordinary_documents_unaffected() {
        assert_eq!(parse_doc("a: 1\nb:\n  c: 2"), {
            let mut inner = Map::default();
            inner.push("c", Value::Int(2));
            let mut outer = Map::default();
            outer.push("a", Value::Int(1));
            outer.push("b", Value::Map(inner));
            Value::Map(outer)
        });
        assert_eq!(parse_doc("---"), Value::Map(Map::default()));
        assert_eq!(parse_doc(""), Value::Map(Map::default()));
        assert_eq!(parse_doc("~"), Value::Map(Map::default()));
    }

    #[test]
    fn numeric_looking_map_key_is_still_refused() {
        let err = parse(b"1: a", Stage::Read, "$", "document").expect_err("must be refused");
        assert_eq!(err.code, code::MALFORMED_DOCUMENT);
        assert_eq!(err.rule, "R-READ-KEY-TYPE");
    }
}
