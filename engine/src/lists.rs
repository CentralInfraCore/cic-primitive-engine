//! The input checks both protocols share (docs/EVAL-CLI.md, "Lists and their observation"), the Rust peer of `go/plan/lists.go`.

use std::collections::{BTreeMap, BTreeSet};

use crate::canonical::over_digit_limit;
use crate::collection::{go_display, Collection};
use crate::conformance::{classify_field, Coverage, FieldVerdict, Observation};
use crate::materialized::MaterializedObject;
use crate::pathtext;
use crate::plan::ConsumedField;
use crate::plan_v2::Refusal;
use crate::reader::Value;

/// A planned path meets a value of the wrong type: a list that is not a list, or a parent that is not an object.
pub const VALUE_TYPE: &str = "E_VALUE_TYPE";
/// The observation names a list observed that is not there, or absent that is there.
pub const COVERAGE_CONTRADICTION: &str = "E_COVERAGE_CONTRADICTION";
/// Protocol 1 only: an element of a planned list cannot be identified (protocol 2 uses the `cic-elemid/1` codes).
pub const ELEMENT_IDENTITY: &str = "E_ELEMENT_IDENTITY";

/// The `{...}` selector of a protocol 1 path segment.
fn selector(segment: &str) -> Option<&str> {
    segment.strip_prefix('{')?.strip_suffix('}')
}

/// The element of a list matching every `k=v` pair of a selector.
pub(crate) fn find_by_constraints<'a>(list: &'a [Value], constraints: &str) -> Option<&'a Value> {
    list.iter().find(|elem| {
        let Value::Map(m) = elem else { return false };
        constraints.split(',').all(|part| {
            let (key, val) = part.split_once('=').unwrap_or((part, ""));
            m.get(key).map_or_else(
                || val == "<nil>",
                |v| go_display(v).is_some_and(|d| d == val),
            )
        })
    })
}

/// The longest planned path, in bytes. With [`MAX_PATH_SEGMENTS`] it keeps the checks over a path and the paths around it
/// linear in the size of a request.
pub const MAX_PATH_BYTES: usize = 4096;
/// The deepest planned path.
pub const MAX_PATH_SEGMENTS: usize = 64;

/// A protocol 1 planned path without its leading `/`, the one form paths are compared in; `None` unless it has at most one
/// leading `/`, at least one segment, no empty segment and lies within the bounds.
pub(crate) fn legacy_path(path: &str) -> Option<&str> {
    let rest = path.strip_prefix('/').unwrap_or(path);
    let ok = path.len() <= MAX_PATH_BYTES
        && rest.split('/').all(|s| !s.is_empty())
        && rest.split('/').count() <= MAX_PATH_SEGMENTS;
    ok.then_some(rest)
}

/// The one name of a protocol 1 path under which coverage is looked up: without the leading `/`, the root empty, and with
/// the doubled separator of a slashed element field taken as one. `a` and `/a` are one path.
pub(crate) fn legacy_name(path: &str) -> String {
    path.strip_prefix('/').unwrap_or(path).replace("}//", "}/")
}

/// A number that is not finite refuses the input before anything else, wherever it is on either side, planned or not. (An
/// underflow is refused by the reader, where the written number is still at hand.)
pub(crate) fn check_numbers(
    intent: &MaterializedObject,
    observed: &MaterializedObject,
) -> Result<(), Refusal> {
    fn finite(v: &Value) -> bool {
        match v {
            Value::Float(f) => f.is_finite(),
            Value::Decimal(d) => !over_digit_limit(d.as_str()),
            Value::BigInt(n) => !over_digit_limit(n.as_str()),
            Value::Seq(items) => items.iter().all(finite),
            Value::Map(m) => m.iter().all(|(_, item)| finite(item)),
            _ => true,
        }
    }
    for (side, root) in [("intent", intent), ("observed", observed)] {
        if !root.iter().filter_map(|(_, f)| f.value()).all(finite) {
            return Err(Refusal {
                code: "E_REQUEST_INVALID",
                side,
            });
        }
    }
    Ok(())
}

/// The observation under the one name of every path.
pub(crate) fn legacy_observation(obs: &Observation) -> Result<Observation, Refusal> {
    obs.renamed(legacy_name).map_err(|_| Refusal {
        code: COVERAGE_CONTRADICTION,
        side: "observed",
    })
}

/// Refuses an observation entry below a planned collection whose element segment is a `{...}` that is none of the identities the
/// two sides hold, in the spelling the identities are written in: `{k=1.0}` for the element `{k=1}` (or `{b=2,a=1}` for
/// `{a=1,b=2}`) binds nothing, so its coverage would be dropped without a word. `obs` is the one the names are already
/// rewritten in.
pub(crate) fn check_observation_selectors(
    obs: &Observation,
    collection_path: &str,
    identities: &[String],
) -> Result<(), Refusal> {
    let prefix = format!("{}/", legacy_name(collection_path));
    for path in obs.paths() {
        let Some(rest) = path.strip_prefix(&prefix) else {
            continue;
        };
        if !rest.starts_with('{') {
            continue;
        }
        let seg = rest.split('/').next().unwrap_or(rest);
        if !identities
            .iter()
            .any(|id| seg.strip_prefix('{').and_then(|s| s.strip_suffix('}')) == Some(id.as_str()))
        {
            return Err(Refusal {
                code: "E_REQUEST_INVALID",
                side: "observed",
            });
        }
    }
    Ok(())
}

/// Refuses a coverage that says the opposite of the observed value: observed and not there, or absent and there.
pub(crate) fn check_presence(coverage: Coverage, present: bool) -> Result<(), Refusal> {
    match (coverage, present) {
        (Coverage::Observed, false) | (Coverage::Absent, true) => Err(Refusal {
            code: COVERAGE_CONTRADICTION,
            side: "observed",
        }),
        _ => Ok(()),
    }
}

/// Refuses a `{...}` segment that does not name one element: more than one element of a side matches it, or the elements it
/// names on the two sides hold keys of different JSON types. `values` are the intent and the observed value the segments
/// start at.
pub(crate) fn check_selectors(
    mut values: [Option<&Value>; 2],
    segments: &[&str],
) -> Result<(), Refusal> {
    for seg in segments {
        let Some(constraints) = selector(seg) else {
            values = values.map(|v| match v {
                Some(Value::Map(m)) => m.get(seg),
                _ => None,
            });
            continue;
        };
        for (i, side) in ["intent", "observed"].into_iter().enumerate() {
            let list: &[Value] = match values[i] {
                Some(Value::Seq(l)) => l,
                _ => &[],
            };
            let mut matching = list
                .iter()
                .filter(|e| find_by_constraints(std::slice::from_ref(*e), constraints).is_some());
            values[i] = matching.next();
            if matching.next().is_some() {
                return Err(Refusal {
                    code: ELEMENT_IDENTITY,
                    side,
                });
            }
        }
        if let [Some(a), Some(b)] = values {
            let keys: Vec<String> = constraints
                .split(',')
                .map(|p| p.split_once('=').map_or(p, |(k, _)| k).to_string())
                .collect();
            if !key_types_agree(&keys, a, b) {
                return Err(Refusal {
                    code: ELEMENT_IDENTITY,
                    side: "observed",
                });
            }
        }
    }
    Ok(())
}

/// Whether a protocol 1 key name can be written in the selector of an element path.
pub(crate) fn legacy_key_name(name: &str) -> bool {
    !name.is_empty() && !name.contains(['/', ',', '=', '{', '}'])
}

/// The prefixes of a path without a leading `/` that end before a `/`.
pub(crate) fn legacy_outer(path: &str) -> Vec<String> {
    path.match_indices('/')
        .map(|(i, _)| path[..i].to_string())
        .collect()
}

/// Whether one planned path lies inside another; `outer` lists the paths around a path.
pub(crate) fn nested(paths: &[&str], outer: fn(&str) -> Vec<String>) -> bool {
    let planned: BTreeSet<&str> = paths.iter().copied().collect();
    paths
        .iter()
        .any(|p| outer(p).iter().any(|a| planned.contains(a.as_str())))
}

/// Refuses an observation that says of a path what its own entry for an enclosing path denies: below a path recorded as not
/// observed nothing is observed, and below one recorded unobserved or unknown nothing is proven absent either. An enclosing
/// path without an entry says nothing.
pub(crate) fn check_ancestors(
    obs: &Observation,
    own: Coverage,
    ancestors: &[String],
) -> Result<(), Refusal> {
    let denied = ancestors.iter().filter_map(|a| obs.recorded(a)).any(|c| {
        c != Coverage::Observed
            && (own == Coverage::Observed || (own == Coverage::Absent && c != Coverage::Absent))
    });
    if denied {
        return Err(Refusal {
            code: COVERAGE_CONTRADICTION,
            side: "observed",
        });
    }
    Ok(())
}

/// The names of the paths around a protocol 1 path, the root first.
pub(crate) fn enclosing(path: &str) -> Vec<String> {
    std::iter::once(String::new())
        .chain(legacy_outer(&legacy_name(path)))
        .collect()
}

/// The paths around a canonical `cic-path/1` path, the root first.
pub(crate) fn enclosing_v2(path: &str) -> Vec<String> {
    let Ok(segs) = pathtext::parse(path) else {
        return Vec::new();
    };
    let inner = (1..segs.len()).filter_map(|k| pathtext::format(&segs[..k]).ok());
    std::iter::once("$".to_string()).chain(inner).collect()
}

/// Refuses a path whose parent value is present and cannot hold the next segment: a field needs an object, a selector a list.
pub(crate) fn check_parents(
    mut value: &Value,
    segments: &[&str],
    side: &'static str,
) -> Result<(), Refusal> {
    let bad = Refusal {
        code: VALUE_TYPE,
        side,
    };
    for seg in segments {
        let next = if let Some(inner) = selector(seg) {
            let Value::Seq(list) = value else {
                return Err(bad);
            };
            find_by_constraints(list, inner)
        } else {
            let Value::Map(m) = value else {
                return Err(bad);
            };
            m.get(seg)
        };
        match next {
            Some(v) => value = v,
            None => return Ok(()),
        }
    }
    Ok(())
}

/// [`check_parents`] from the root object: the first segment is the object key.
pub(crate) fn check_path(
    root: &MaterializedObject,
    segments: &[&str],
    side: &'static str,
) -> Result<(), Refusal> {
    let Some((first, rest)) = segments.split_first() else {
        return Ok(());
    };
    match root.get(first).and_then(|f| f.value()) {
        Some(v) => check_parents(v, rest, side),
        None => Ok(()),
    }
}

/// The list a collection path names: `None` when there is no value; a present value that is not a list is refused.
pub(crate) fn list_at<'a>(
    value: Option<&'a Value>,
    side: &'static str,
) -> Result<Option<&'a [Value]>, Refusal> {
    match value {
        None => Ok(None),
        Some(Value::Seq(l)) => Ok(Some(l)),
        Some(_) => Err(Refusal {
            code: VALUE_TYPE,
            side,
        }),
    }
}

/// What is known of one planned list when its own verdict is judged.
pub(crate) struct ListFacts<'a> {
    pub coverage: Coverage,
    pub intent_present: bool,
    pub observed_present: bool,
    /// The number of identities on either side.
    pub elements: usize,
    pub observed_ids: BTreeSet<String>,
    /// For each identity found on one side only, the paths its element verdicts are recorded under.
    pub only_one_side: &'a [Vec<String>],
}

/// Judges a planned list itself, apart from its elements: see `judgeList` in `go/plan/lists.go` for the rule.
pub(crate) fn judge_list(
    fields: &mut BTreeMap<String, FieldVerdict>,
    consumed: &mut BTreeMap<String, ConsumedField>,
    path: &str,
    facts: ListFacts<'_>,
) -> Result<(), Refusal> {
    let contradiction = Refusal {
        code: COVERAGE_CONTRADICTION,
        side: "observed",
    };
    let verdict = match facts.coverage {
        Coverage::Observed => {
            if !facts.observed_present {
                return Err(contradiction);
            }
            if facts.elements == 0 {
                Some(if facts.intent_present {
                    FieldVerdict::Conformant
                } else {
                    FieldVerdict::Drift
                })
            } else {
                let hidden = facts.only_one_side.iter().any(|paths| {
                    !paths.iter().any(|p| {
                        matches!(
                            fields.get(p),
                            Some(FieldVerdict::Drift | FieldVerdict::NotComparable)
                        )
                    })
                });
                hidden.then_some(FieldVerdict::Drift)
            }
        }
        Coverage::Absent => {
            if facts.observed_present {
                return Err(contradiction);
            }
            Some(classify_field(facts.coverage, facts.intent_present, false))
        }
        Coverage::Unobserved | Coverage::Unknown => {
            Some(classify_field(facts.coverage, facts.intent_present, false))
        }
    };
    if let Some(v) = verdict {
        let ids = Value::Seq(facts.observed_ids.into_iter().map(Value::Str).collect());
        fields.insert(path.to_string(), v);
        consumed.insert(
            path.to_string(),
            ConsumedField::from_coverage(facts.coverage, &ids),
        );
    }
    Ok(())
}

/// The protocol 1 identity of every element of one side's list, in order, or a refusal: an element must be an object, every
/// key present with a string, boolean or finite number value free of the path separators, and no identity may repeat.
pub(crate) fn identify(
    collection: &Collection,
    list: &[Value],
    side: &'static str,
) -> Result<Vec<String>, Refusal> {
    let bad = Refusal {
        code: ELEMENT_IDENTITY,
        side,
    };
    let mut seen = BTreeSet::new();
    let mut out = Vec::with_capacity(list.len());
    for elem in list {
        let Value::Map(m) = elem else {
            return Err(bad);
        };
        for key in &collection.keys {
            let writable = match m.get(key) {
                None | Some(Value::Null | Value::Seq(_) | Value::Map(_)) => false,
                Some(v) => go_display(v).is_some_and(|d| !d.contains(',') && !d.contains('/')),
            };
            if !writable {
                return Err(bad);
            }
        }
        let id = collection.element_key(elem);
        if id.is_empty() || !seen.insert(id.clone()) {
            return Err(bad);
        }
        out.push(id);
    }
    Ok(out)
}

/// Whether two elements of one identity hold keys of the same JSON types.
pub(crate) fn key_types_agree(keys: &[String], a: &Value, b: &Value) -> bool {
    let kind = |e: &Value, k: &str| match e {
        Value::Map(m) => match m.get(k) {
            Some(Value::Str(_)) => 1,
            Some(Value::Bool(_)) => 2,
            _ => 3,
        },
        _ => 0,
    };
    keys.iter().all(|k| kind(a, k) == kind(b, k))
}

#[cfg(test)]
mod key_type_tests {
    use super::*;
    use crate::reader::Map;

    fn element(v: Value) -> Value {
        Value::Map(Map::from_pairs([("k".to_string(), v)]).expect("one member"))
    }

    // a library caller can hand over keys the command never would: a boolean is neither a string nor any other value
    #[test]
    fn a_boolean_key_agrees_only_with_a_boolean() {
        let keys = ["k".to_string()];
        let (yes, other) = (element(Value::Bool(true)), element(Value::Null));
        assert!(key_types_agree(&keys, &yes, &yes));
        assert!(!key_types_agree(&keys, &yes, &other));
        assert!(!key_types_agree(
            &keys,
            &yes,
            &element(Value::Str("true".to_string()))
        ));
    }
}

#[cfg(test)]
mod observation_selector_tests {
    use super::*;

    fn refused(identities: &[&str], entry: &str) -> bool {
        let mut obs = Observation::new();
        obs.set(entry, Coverage::Observed);
        let ids: Vec<String> = identities.iter().map(|s| s.to_string()).collect();
        // the refusal is the same code, on the same side, as the Go library's
        match check_observation_selectors(&obs, "/l", &ids) {
            Err(r) => {
                assert_eq!((r.code, r.side), ("E_REQUEST_INVALID", "observed"));
                true
            }
            Ok(()) => false,
        }
    }

    // a segment that ends in a multi-byte character must be refused like any other spelling that is none of the identities,
    // never cut inside the character
    #[test]
    fn a_selector_ending_in_a_multibyte_character_is_refused_not_a_panic() {
        // the segment is two bytes longer than the identity, so a byte cut at the closing brace lands inside the character
        for id in ["a", "1", "-0.0", "k=1"] {
            let seg = format!("{{{}\u{e9}", "x".repeat(id.len() - 1));
            assert_eq!(seg.len(), id.len() + 2);
            assert!(refused(&[id], &format!("l/{seg}/v")), "{id}");
            assert!(refused(&[id], &format!("l/{seg}")), "{id}");
        }
    }

    // a segment without its closing brace names nothing, however long it is
    #[test]
    fn a_selector_without_its_closing_brace_is_refused() {
        assert!(refused(&["1"], "l/{k=1X/v"));
        assert!(refused(&["1"], "l/{k=1X"));
        assert!(refused(&["k=1"], "l/{k=1X"));
        assert!(refused(&["k=1"], "l/{k=1"));
    }

    #[test]
    fn the_spelling_of_an_identity_is_still_accepted() {
        assert!(!refused(&["k=1"], "l/{k=1}"));
        assert!(!refused(&["k=1"], "l/{k=1}/v"));
        assert!(!refused(&["k=\u{e9}"], "l/{k=\u{e9}}/v"));
        assert!(refused(&["k=1"], "l/{k=1.0}/v"));
    }
}
