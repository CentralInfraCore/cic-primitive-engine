//! `cic-primitive eval`: protocol 2 of the evaluator process, the Rust peer of the Go `cic-primitive-eval` (docs/EVAL-CLI.md).
//!
//! An ADAPTER over `cic_primitive_engine::verdict_v2::evaluate_and_build_v2`: it decodes one request from standard input, calls the
//! library and writes one response to standard output. It has no semantics of its own. Protocol 1 (the legacy) is not spoken here:
//! such a request is `E_PROTOCOL`. Exit codes: 0 a verdict, 2 usage or protocol, 3 request rejected, 4 internal.

use cic_primitive_engine::canonical::digest;
use cic_primitive_engine::conformance::{CompareType, Coverage, Observation};
use cic_primitive_engine::elemid::{KeyKind, KeySpec, Profile, POC_LIMIT};
use cic_primitive_engine::materialized::{
    Capability, FieldEvidence, IntentEvidence, MaterializedField, MaterializedObject,
};
use cic_primitive_engine::pathtext::{self, Seg};
use cic_primitive_engine::plan::{ConsumedField, FieldPlan};
use cic_primitive_engine::plan_v2::{CollectionPlanV2, ConformancePlanV2};
use cic_primitive_engine::reader::{self, Value};
use cic_primitive_engine::verdict_v2::{evaluate_and_build_v2, BuildError, PROFILE_ID_POC};
use cic_primitive_engine::Stage;
use serde::Deserialize;
use serde_json::value::RawValue;
use std::collections::{BTreeMap, BTreeSet};
use std::io::{Read, Write};

/// The request is bounded.
const MAX_REQUEST: usize = 4 << 20;

/// A value that has to be written as a JSON object. The derived `Deserialize` of a struct also reads a JSON array, member by member in the
/// declared order, which would make `[2,...]` the same request as the object: the contract reads a request strictly and the Go program refuses
/// every array where an object is due (docs/EVAL-CLI.md), so every wire struct below is read through this wrapper.
struct Obj<T>(T);

impl<'de, T: Deserialize<'de>> Deserialize<'de> for Obj<T> {
    fn deserialize<D: serde::Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        let raw: &'de RawValue = <&'de RawValue>::deserialize(d)?;
        if !raw.get().trim_start().starts_with('{') {
            return Err(serde::de::Error::custom("an object is required here"));
        }
        serde_json::from_str::<T>(raw.get())
            .map(Obj)
            .map_err(serde::de::Error::custom)
    }
}

/// A list of wire objects: every element has to be an object.
fn objects<'de, D: serde::Deserializer<'de>, T: Deserialize<'de>>(
    d: D,
) -> Result<Vec<T>, D::Error> {
    Ok(Vec::<Obj<T>>::deserialize(d)?
        .into_iter()
        .map(|o| o.0)
        .collect())
}

/// One wire object: it has to be an object.
fn object<'de, D: serde::Deserializer<'de>, T: Deserialize<'de>>(d: D) -> Result<T, D::Error> {
    Ok(Obj::<T>::deserialize(d)?.0)
}

/// The members of a protocol 2 request, each kept as its raw text where the original token matters.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Request<'a> {
    protocol: i64,
    path_scheme: String,
    identity_scheme: String,
    profile: String,
    #[serde(borrow)]
    intent: &'a RawValue,
    #[serde(borrow)]
    observed: &'a RawValue,
    #[serde(deserialize_with = "objects")]
    observation: Vec<ObsEntry>,
    #[serde(deserialize_with = "object")]
    plan: PlanWire,
}

/// One observation entry.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ObsEntry {
    path: String,
    coverage: String,
}

/// A planned field.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct FieldWire {
    path: String,
    compare: String,
}

/// A planned keyed list.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct CollWire {
    path: String,
    #[serde(deserialize_with = "objects")]
    keys: Vec<KeyWire>,
    #[serde(deserialize_with = "objects")]
    elements: Vec<FieldWire>,
}

/// A key declaration.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct KeyWire {
    name: String,
    #[serde(rename = "type")]
    kind: String,
}

/// The plan of a request.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct PlanWire {
    #[serde(deserialize_with = "objects")]
    scalars: Vec<FieldWire>,
    #[serde(deserialize_with = "objects")]
    collections: Vec<CollWire>,
}

/// A refusal on its way to the response.
struct Refuse {
    code: String,
    message: String,
    side: &'static str,
    exit: u8,
}

/// An escaped JSON string.
fn jstr(s: &str) -> String {
    serde_json::to_string(s).unwrap_or_else(|_| "\"\"".to_string())
}

/// Whether every number token of a raw JSON text is an integer in its one writing within plus or minus (2^53 - 1): the numeric
/// profile, checked on the original token.
fn profile_ok(raw: &str) -> bool {
    let b = raw.as_bytes();
    let mut i = 0;
    while i < b.len() {
        match b[i] {
            b'"' => {
                i += 1;
                while i < b.len() && b[i] != b'"' {
                    i += if b[i] == b'\\' { 2 } else { 1 };
                }
                i += 1;
            }
            c if c == b'-' || c == b'+' || c.is_ascii_digit() || c == b'.' => {
                let start = i;
                while i < b.len() && matches!(b[i], b'-' | b'+' | b'.' | b'e' | b'E' | b'0'..=b'9')
                {
                    i += 1;
                }
                if !token_ok(&raw[start..i]) {
                    return false;
                }
            }
            _ => i += 1,
        }
    }
    true
}

/// One number token: `0` or `-?[1-9][0-9]*`, magnitude within the profile.
fn token_ok(t: &str) -> bool {
    let digits = t.strip_prefix('-').unwrap_or(t);
    let canonical = t == "0"
        || (digits
            .chars()
            .next()
            .is_some_and(|c| ('1'..='9').contains(&c))
            && digits.chars().all(|c| c.is_ascii_digit()));
    canonical
        && t.parse::<i128>()
            .is_ok_and(|n| n.abs() <= i128::from(POC_LIMIT))
}

/// A fixed-key object from a decoded value.
fn object_of(v: Value) -> Option<BTreeMap<String, Value>> {
    match v {
        Value::Map(m) => Some(m.iter().map(|(k, v)| (k.to_string(), v.clone())).collect()),
        _ => None,
    }
}

/// Wraps the fields of a decoded object into a materialized object whose key set is its own.
fn materialize(
    fields: BTreeMap<String, Value>,
    observed: bool,
    obs: &Observation,
    list_keys: &BTreeSet<&str>,
) -> Result<MaterializedObject, String> {
    let mut out = BTreeMap::new();
    let mut keys = BTreeSet::new();
    for (k, v) in fields {
        keys.insert(k.clone());
        let evidence = if observed {
            if list_keys.contains(k.as_str()) {
                FieldEvidence::Observation(ConsumedField::Observed(v))
            } else {
                // the evidence of a key is the entry of its canonical path; a name with no canonical writing has none
                let covered = pathtext::format(&[Seg::Field(k.clone())])
                    .map_or(Coverage::Unobserved, |path| obs.coverage(&path));
                FieldEvidence::Observation(match covered {
                    Coverage::Observed => ConsumedField::Observed(v),
                    Coverage::Absent => ConsumedField::Absent,
                    Coverage::Unobserved => ConsumedField::Unobserved,
                    Coverage::Unknown => ConsumedField::Unknown,
                })
            }
        } else {
            FieldEvidence::Intent(IntentEvidence::Authored(Some(v)))
        };
        out.insert(
            k,
            MaterializedField {
                capability: Capability::Implemented,
                evidence,
            },
        );
    }
    MaterializedObject::try_new(out, &keys).map_err(|e| e.to_string())
}

/// The member with every escaped surrogate pair written as the character it names: the reader takes each `\u` escape on its
/// own and would refuse valid JSON that the Go command accepts. A surrogate without its pair is left, and refused.
fn pair_surrogates(raw: &str) -> String {
    let unit = |s: &str| {
        let hex = s.strip_prefix("\\u")?.get(..4)?;
        u32::from_str_radix(hex, 16).ok()
    };
    let mut out = String::with_capacity(raw.len());
    let mut rest = raw;
    while let Some(at) = rest.find('\\') {
        out.push_str(&rest[..at]);
        rest = &rest[at..];
        let pair = unit(rest)
            .filter(|h| (0xD800..0xDC00).contains(h))
            .zip(rest.get(6..).and_then(unit))
            .filter(|(_, l)| (0xDC00..0xE000).contains(l))
            .and_then(|(h, l)| char::from_u32(0x1_0000 + ((h - 0xD800) << 10) + (l - 0xDC00)));
        if let Some(c) = pair {
            out.push(c);
            rest = &rest[12..];
        } else {
            // the backslash and the character it escapes stay together, so that an escaped backslash starts nothing
            let end = 1 + rest[1..].chars().next().map_or(0, char::len_utf8);
            out.push_str(&rest[..end]);
            rest = &rest[end..];
        }
    }
    out.push_str(rest);
    out
}

/// Why a raw member is not read as an object.
enum ReadFault {
    /// Its shape or text is wrong: not an object, a repeated member name, an unpaired surrogate escape.
    Shape,
    /// It is `null`: the member is there and holds nothing. Go decodes it to a missing member, which the command names after the protocol.
    Null,
    /// A number in it cannot be read (an underflow). The numeric profile names it, later, in the order of the refusals.
    Number,
}

/// Reads one raw member as a decoded object. `null` is no object here, whatever the YAML reader makes of an empty document.
fn decode_object(raw: &RawValue) -> Result<BTreeMap<String, Value>, ReadFault> {
    if raw.get().trim() == "null" {
        return Err(ReadFault::Null);
    }
    let text = tabs_to_spaces(&pair_surrogates(raw.get()));
    match reader::parse(text.as_bytes(), Stage::Read, "$", "member") {
        Ok(v) => object_of(v).ok_or(ReadFault::Shape),
        Err(e) if e.rule == "R-READ-NUMBER-UNDERFLOW" => Err(ReadFault::Number),
        Err(_) => Err(ReadFault::Shape),
    }
}

/// The compare type named by a request.
fn compare_of(s: &str) -> Option<CompareType> {
    match s {
        "exact" => Some(CompareType::Exact),
        "numeric" => Some(CompareType::Numeric),
        _ => None,
    }
}

/// The coverage named by a request.
fn coverage_of(s: &str) -> Option<Coverage> {
    match s {
        "observed" => Some(Coverage::Observed),
        "absent" => Some(Coverage::Absent),
        "unobserved" => Some(Coverage::Unobserved),
        "unknown" => Some(Coverage::Unknown),
        _ => None,
    }
}

/// The deepest container nesting a request document may have, counted from the root: the request object is level 1, a member
/// object or array of it level 2, and so on. A deeper document is `E_REQUEST_INVALID` in both programs (docs/EVAL-CLI.md).
const MAX_NESTING: usize = 256;

/// Says whether the document opens more than `MAX_NESTING` containers at once. It reads the bytes only (a string is skipped as a
/// string), before any decoder sees them, so that the limit is the contract's and not a decoder's.
fn nests_too_deep(raw: &[u8]) -> bool {
    let (mut depth, mut in_string, mut i) = (0usize, false, 0usize);
    while i < raw.len() {
        let c = raw[i];
        if in_string {
            if c == b'\\' {
                i += 1;
            } else if c == b'"' {
                in_string = false;
            }
        } else if c == b'"' {
            in_string = true;
        } else if c == b'{' || c == b'[' {
            depth += 1;
            if depth > MAX_NESTING {
                return true;
            }
        } else if (c == b'}' || c == b']') && depth > 0 {
            depth -= 1;
        }
        i += 1;
    }
    false
}

/// Replaces the tabs between tokens by spaces (a tab is JSON whitespace, but the reader below speaks YAML, where it is not); a tab
/// inside a string is left as it is.
fn tabs_to_spaces(text: &str) -> String {
    let (mut out, mut in_string, mut escaped) = (String::with_capacity(text.len()), false, false);
    for ch in text.chars() {
        let keep = if in_string {
            if escaped {
                escaped = false;
            } else if ch == '\\' {
                escaped = true;
            } else if ch == '"' {
                in_string = false;
            }
            true
        } else {
            if ch == '"' {
                in_string = true;
            }
            ch != '\t'
        };
        out.push(if keep { ch } else { ' ' });
    }
    out
}

/// Builds the response document of a verdict, or the refusal.
fn evaluate(raw: &str) -> Result<(Vec<u8>, String), Refuse> {
    let bad = |message: String| Refuse {
        code: "E_REQUEST_INVALID".into(),
        message,
        side: "",
        exit: 3,
    };
    // the protocol number first: a request of another protocol is E_PROTOCOL, never decoded as protocol 2 (no fallback to the legacy)
    #[derive(Deserialize)]
    struct Header {
        protocol: Option<i64>,
    }
    if let Ok(Obj(h)) = serde_json::from_str::<Obj<Header>>(raw) {
        // a missing or null protocol is a malformed request, not another protocol (as in the Go command)
        if h.protocol.is_none() {
            return Err(bad("protocol is required".into()));
        }
        if h.protocol != Some(2) {
            return Err(Refuse {
                code: "E_PROTOCOL".into(),
                message: "this command speaks protocol 2 only".into(),
                side: "",
                exit: 2,
            });
        }
    }
    let Obj(rq): Obj<Request> = serde_json::from_str(raw).map_err(|e| bad(e.to_string()))?;
    // the request document comes first: its shape and text, the members of the states included, before the protocol and the
    // profile are looked at, as in the Go command (a number that cannot be read is the numeric profile's to name)
    for (side, member) in [("intent", rq.intent), ("observed", rq.observed)] {
        if matches!(decode_object(member), Err(ReadFault::Shape)) {
            return Err(bad(format!(
                "{side} must be an object with every member written once and its text well formed"
            )));
        }
    }
    if rq.protocol != 2
        || rq.path_scheme != "cic-path/1"
        || rq.identity_scheme != "cic-elemid/1"
        || rq.profile != PROFILE_ID_POC
    {
        return Err(Refuse { code: "E_PROTOCOL".into(), message: "protocol 2 needs path_scheme cic-path/1, identity_scheme cic-elemid/1 and profile cic-poc-numeric/1".into(), side: "", exit: 2 });
    }
    // a null state is a missing one, named after the protocol (as the Go command does)
    if [rq.intent, rq.observed]
        .iter()
        .any(|m| matches!(decode_object(m), Err(ReadFault::Null)))
    {
        return Err(bad("intent and observed are required".into()));
    }
    for (side, member) in [("intent", rq.intent), ("observed", rq.observed)] {
        if !profile_ok(member.get()) {
            return Err(Refuse {
                code: "E_NUMERIC_PROFILE".into(),
                message: format!("a number in the {side} state is outside cic-poc-numeric/1"),
                side,
                exit: 3,
            });
        }
    }
    let mut obs = Observation::new();
    for o in &rq.observation {
        if obs.recorded(&o.path).is_some() {
            return Err(bad(format!(
                "the observation names the path {:?} twice",
                o.path
            )));
        }
        obs.set(
            &o.path,
            coverage_of(&o.coverage)
                .ok_or_else(|| bad(format!("unknown coverage {:?}", o.coverage)))?,
        );
    }
    // a compare type that is neither `exact` nor `numeric` is a plan that is not well formed (`E_PLAN_INVALID`), named where the plan
    // is validated, as the Go command does; the plan carries `exact` in its place until then
    let mut unknown_compare = false;
    let mut field_plan = |f: &FieldWire| {
        let compare = compare_of(&f.compare).unwrap_or_else(|| {
            unknown_compare = true;
            CompareType::Exact
        });
        FieldPlan {
            path: f.path.clone(),
            compare,
        }
    };
    let mut plan = ConformancePlanV2::default();
    for f in &rq.plan.scalars {
        plan.scalars.push(field_plan(f));
    }
    for c in &rq.plan.collections {
        let keys = c
            .keys
            .iter()
            .map(|k| KeySpec {
                name: k.name.clone(),
                kind: match k.kind.as_str() {
                    "string" => KeyKind::String,
                    "integer" => KeyKind::Integer,
                    other => KeyKind::Other(other.to_string()),
                },
            })
            .collect();
        let mut elements = Vec::new();
        for e in &c.elements {
            elements.push(field_plan(e));
        }
        plan.collections.push(CollectionPlanV2 {
            path: c.path.clone(),
            keys,
            elements,
        });
    }
    if unknown_compare {
        return Err(Refuse {
            code: "E_PLAN_INVALID".into(),
            message: "the plan is refused".into(),
            side: "",
            exit: 3,
        });
    }
    plan.validate().map_err(|r| Refuse {
        code: r.code.to_string(),
        message: "the plan is refused".into(),
        side: r.side,
        exit: 3,
    })?;
    if let Some(o) = rq
        .observation
        .iter()
        .find(|o| pathtext::parse(&o.path).is_err())
    {
        return Err(bad(format!(
            "the observation entry {:?} is no cic-path/1 path",
            o.path
        )));
    }
    let intent_fields =
        decode_object(rq.intent).map_err(|_| bad("intent must be an object".into()))?;
    let observed_fields =
        decode_object(rq.observed).map_err(|_| bad("observed must be an object".into()))?;
    let intent = materialize(intent_fields, false, &obs, &BTreeSet::new()).map_err(bad)?;
    // the value of a planned list, and the parent of a nested planned scalar, stay readable whatever their coverage says, so
    // that a wrong type cannot hide; the object key is read by the path grammar, never cut as text
    let through = |path: &str, list: bool| {
        let segs = pathtext::parse(path).ok()?;
        match segs.first() {
            Some(Seg::Field(name)) if list || segs.len() > 1 => Some(name.clone()),
            _ => None,
        }
    };
    let lists = rq
        .plan
        .collections
        .iter()
        .filter_map(|c| through(&c.path, true));
    let scalars = rq
        .plan
        .scalars
        .iter()
        .filter_map(|f| through(&f.path, false));
    let owned: BTreeSet<String> = lists.chain(scalars).collect();
    let list_keys: BTreeSet<&str> = owned.iter().map(String::as_str).collect();
    // a planned top level field the observation calls absent while the request carries a value for it: only the wire can show
    // this, the materialized object holds no value under a coverage other than observed
    let there = plan
        .scalars
        .iter()
        .any(|f| match pathtext::parse(&f.path).ok().as_deref() {
            Some([Seg::Field(name)]) => {
                observed_fields.contains_key(name) && obs.coverage(&f.path) == Coverage::Absent
            }
            _ => false,
        });
    if there {
        return Err(Refuse {
            code: "E_COVERAGE_CONTRADICTION".into(),
            message: "a field is covered absent and is there".into(),
            side: "observed",
            exit: 3,
        });
    }
    let observed = materialize(observed_fields, true, &obs, &list_keys).map_err(bad)?;
    match evaluate_and_build_v2(&intent, &observed, &obs, &plan, Profile::PoC) {
        Ok(v) => {
            let canon = v.canonical_bytes().map_err(|e| Refuse {
                code: "E_INTERNAL".into(),
                message: e.to_string(),
                side: "",
                exit: 4,
            })?;
            let d = digest(&canon);
            Ok((canon, d))
        }
        Err(BuildError::Refused(r)) => Err(Refuse {
            code: r.code.to_string(),
            message: "the request is refused".into(),
            side: r.side,
            exit: 3,
        }),
        Err(BuildError::Internal(m)) => Err(Refuse {
            code: "E_INTERNAL".into(),
            message: m,
            side: "",
            exit: 4,
        }),
    }
}

/// The version of the evaluator both programs report (docs/EVAL-CLI.md, section "Versions").
const EVALUATOR_VERSION: &str = "0.3.0";

/// Reads one request from standard input, writes one response to standard output and returns the exit code.
pub fn run() -> u8 {
    let mut buf = Vec::new();
    if std::io::stdin()
        .take(MAX_REQUEST as u64 + 1)
        .read_to_end(&mut buf)
        .is_err()
    {
        return 4;
    }
    let engine = format!(
        "{{\"name\":\"cic-primitive-eval\",\"version\":\"{EVALUATOR_VERSION}\",\"source\":\"rust\"}}"
    );
    let request_digest = digest(&buf);
    let rejected = |code: &str, message: &str| {
        format!("{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"error\":{{\"code\":{},\"message\":{}}}}}\n", jstr(&request_digest), jstr(code), jstr(message))
    };
    // the whole request was not read, so no digest can bind it (E_REQUEST_TOO_LARGE carries none)
    let too_large = format!("{{\"protocol\":2,\"engine\":{engine},\"error\":{{\"code\":\"E_REQUEST_TOO_LARGE\",\"message\":\"the request is too large\"}}}}\n");
    let (doc, exit) = if buf.len() > MAX_REQUEST {
        (too_large, 3)
    } else {
        match std::str::from_utf8(&buf) {
            Err(_) => (rejected("E_REQUEST_INVALID", "the request is not UTF-8"), 3),
            Ok(_) if nests_too_deep(&buf) => (
                rejected("E_REQUEST_INVALID", "the request nests deeper than 256 container levels"),
                3,
            ),
            Ok(s) => match evaluate(s) {
                Ok((canon, verdict_digest)) => (
                    format!(
                        "{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"path_scheme\":\"cic-path/1\",\"identity_scheme\":\"cic-elemid/1\",\"profile\":{},\"verdict\":{},\"verdict_digest\":{}}}\n",
                        jstr(&request_digest),
                        jstr(PROFILE_ID_POC),
                        String::from_utf8_lossy(&canon),
                        jstr(&verdict_digest)
                    ),
                    0,
                ),
                Err(r) => {
                    let side = if r.side.is_empty() { String::new() } else { format!(",\"side\":{}", jstr(r.side)) };
                    (
                        format!("{{\"protocol\":2,\"engine\":{engine},\"request_digest\":{},\"error\":{{\"code\":{},\"message\":{}{side}}}}}\n", jstr(&request_digest), jstr(&r.code), jstr(&r.message)),
                        r.exit,
                    )
                }
            },
        }
    };
    if std::io::stdout().write_all(doc.as_bytes()).is_err() {
        return 4;
    }
    exit
}

#[cfg(test)]
mod surrogate_tests {
    use super::pair_surrogates;

    /// One backslash, then the rest: no tool has to read an escape in this file.
    fn esc(rest: &str) -> String {
        format!("{}{rest}", '\u{5c}')
    }

    #[test]
    fn a_pair_becomes_its_character() {
        let low = |h: &str, l: &str| format!("{}{}", esc(h), esc(l));
        assert_eq!(pair_surrogates(&low("ud800", "udc00")), "\u{10000}");
        assert_eq!(pair_surrogates(&low("ud83d", "ude00")), "\u{1f600}");
        assert_eq!(pair_surrogates(&low("udbff", "udfff")), "\u{10ffff}");
    }

    #[test]
    fn everything_else_stays_as_written() {
        // an escaped backslash starts no escape, whatever follows it
        let after_backslash = format!("{}{}{}", esc(""), esc("ud83d"), esc("ude00"));
        for text in [
            after_backslash,
            esc("ud800"),
            esc("udc00"),
            format!("{}{}", esc("ud800"), esc("u0041")),
            esc("\""),
            esc("n"),
            "plain".to_string(),
        ] {
            assert_eq!(pair_surrogates(&text), text);
        }
    }
}

#[cfg(test)]
mod numeric_profile_tests {
    //! The PoC numeric profile (`cic-poc-numeric/1`) on its normative corpus, `fixtures/numeric-profile/vectors.json`: the original tokens,
    //! each inside every wrapper, whole raw texts, and malformed texts that the check must survive. The Forms library applies the same file.
    use super::profile_ok;
    use std::{sync::mpsc, thread, time::Duration};

    /// `profile_ok` on `text`, with a deadline: a check that does not terminate is a failed assertion here, not a hang that only the
    /// mutation harness's own timeout would notice (a mutant of a loop step makes the scan stand still).
    fn answer(text: &str) -> bool {
        let (tx, rx) = mpsc::channel();
        let owned = text.to_string();
        thread::spawn(move || {
            let _ = tx.send(profile_ok(&owned));
        });
        rx.recv_timeout(Duration::from_secs(5))
            .unwrap_or_else(|_| panic!("profile_ok did not terminate on {text:?}"))
    }

    fn corpus() -> serde_json::Value {
        let raw = std::fs::read_to_string(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../fixtures/numeric-profile/vectors.json"
        ))
        .expect("the numeric profile corpus");
        serde_json::from_str(&raw).expect("json")
    }

    #[test]
    fn every_token_in_every_wrapper() {
        let doc = corpus();
        assert_eq!(doc["contract"], "cic-poc-numeric/1");
        assert_eq!(doc["limit"], 9_007_199_254_740_991_u64);
        let wrappers = doc["wrappers"].as_array().unwrap();
        let tokens = doc["tokens"].as_array().unwrap();
        assert!(
            wrappers.len() >= 4 && tokens.len() >= 30,
            "a thin corpus passes trivially"
        );
        for t in tokens {
            let (id, token) = (t["id"].as_str().unwrap(), t["token"].as_str().unwrap());
            let want = t["expect"] == "accept";
            for w in wrappers {
                let text = w.as_str().unwrap().replace("$T", token);
                assert_eq!(answer(&text), want, "{id}: {token:?} inside {text:?}");
            }
        }
    }

    #[test]
    fn whole_raw_texts() {
        let doc = corpus();
        let raws = doc["raw"].as_array().unwrap();
        assert!(raws.len() >= 15);
        for r in raws {
            let (id, text) = (r["id"].as_str().unwrap(), r["raw"].as_str().unwrap());
            assert_eq!(answer(text), r["expect"] == "accept", "{id}: {text:?}");
        }
    }

    #[test]
    fn a_malformed_text_never_panics() {
        let doc = corpus();
        let cases = doc["no_panic"].as_array().unwrap();
        assert!(cases.len() >= 8);
        for c in cases {
            // only the survival is part of the contract: a panic fails the test, whatever the answer
            let _ = answer(c["raw"].as_str().unwrap());
        }
    }
}

#[cfg(test)]
mod depth_tests {
    use super::{nests_too_deep, tabs_to_spaces};

    fn nested(levels: usize) -> Vec<u8> {
        let mut v = vec![b'['; levels];
        v.extend(vec![b']'; levels]);
        v
    }

    #[test]
    fn the_limit_is_256_levels_counted_from_the_root() {
        assert!(!nests_too_deep(&nested(255)));
        assert!(!nests_too_deep(&nested(256)));
        assert!(nests_too_deep(&nested(257)));
    }

    #[test]
    fn closing_a_container_gives_the_level_back() {
        let mut doc = Vec::new();
        for _ in 0..300 {
            doc.extend_from_slice(b"[]");
        }
        assert!(!nests_too_deep(&doc));
    }

    #[test]
    fn braces_give_the_level_back_too_and_a_closer_without_an_opener_is_ignored() {
        let mut doc = Vec::new();
        for _ in 0..300 {
            doc.extend_from_slice(b"{}");
        }
        assert!(!nests_too_deep(&doc));
        // a stray closer at level 0 is not a level below zero (the decoders refuse such a document later)
        assert!(!nests_too_deep(b"]}]}"));
        let mut doc = b"]]]".to_vec();
        doc.extend(vec![b'['; 256]);
        assert!(!nests_too_deep(&doc));
    }

    #[test]
    fn a_bracket_in_a_string_is_not_a_level() {
        let doc = format!("[\"{}\"]", "[".repeat(400));
        assert!(!nests_too_deep(doc.as_bytes()));
        // an escaped quote does not end the string
        let doc = format!("[\"\\\"{}\"]", "[".repeat(400));
        assert!(!nests_too_deep(doc.as_bytes()));
    }

    #[test]
    fn a_string_ends_at_its_closing_quote_and_what_follows_is_counted() {
        // `["a"` then 256 more openings: 257 levels in all, so too deep (a string that never ended would hide them)
        let mut doc = b"[\"a\"".to_vec();
        doc.extend(vec![b'['; 256]);
        assert!(nests_too_deep(&doc));
        // an escaped backslash does not escape the quote after it: the string ends there
        let mut doc = b"[\"a\\\\\"".to_vec();
        doc.extend(vec![b'['; 256]);
        assert!(nests_too_deep(&doc));
        // an escaped quote does not end it: the openings after it are still inside the string
        let mut doc = b"[\"a\\\"".to_vec();
        doc.extend(vec![b'['; 400]);
        assert!(!nests_too_deep(&doc));
        // the byte after a backslash is skipped as one: the closing quote right after `\\\"` ends the string
        let mut doc = b"[\"\\\"\"".to_vec();
        doc.extend(vec![b'['; 256]);
        assert!(nests_too_deep(&doc));
    }

    #[test]
    fn a_tab_between_tokens_is_a_space_and_a_tab_in_a_string_stays() {
        assert_eq!(tabs_to_spaces("{\"a\":\t1}"), "{\"a\": 1}");
        assert_eq!(tabs_to_spaces("{\"a\":\"x\ty\"}"), "{\"a\":\"x\ty\"}");
        assert_eq!(tabs_to_spaces("[\"\\\"\t\"]"), "[\"\\\"\t\"]");
    }
}
