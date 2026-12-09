package plan

import (
	"fmt"
	"sort"
	"strings"

	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/pathtext"
)

// Refusal codes of the input checks both protocols share (docs/EVAL-CLI.md, "Lists and their observation").
const (
	// CodeValueType: a planned path meets a value of the wrong type: a list that is not a list, or a parent that is not an object.
	CodeValueType = "E_VALUE_TYPE"
	// CodeCoverageContradiction: the observation names a list observed that is not there, or absent that is there.
	CodeCoverageContradiction = "E_COVERAGE_CONTRADICTION"
	// CodeElementIdentity: protocol 1 only, an element of a planned list cannot be identified (protocol 2 refuses it with the
	// cic-elemid/1 codes).
	CodeElementIdentity = "E_ELEMENT_IDENTITY"
)

// Bounds of a planned path. They keep the checks over a path and the paths around it linear in the size of a request.
const (
	// MaxPathBytes is the longest planned path.
	MaxPathBytes = 4096
	// MaxPathSegments is the deepest planned path.
	MaxPathSegments = 64
)

// legacyPath reads a protocol 1 planned path: at most one leading "/", at least one segment, no empty segment, within the
// bounds. It returns the path without the leading "/", the one form paths are compared in.
func legacyPath(path string) (string, bool) {
	rest := strings.TrimPrefix(path, "/")
	if len(path) > MaxPathBytes || rest == "" || strings.HasPrefix(rest, "/") || strings.HasSuffix(rest, "/") ||
		strings.Contains(rest, "//") || strings.Count(rest, "/") >= MaxPathSegments {
		return "", false
	}
	return rest, true
}

// LegacyName is the one name of a protocol 1 path under which coverage is looked up: without the leading "/", the root
// empty, and with the doubled separator an element path gets from an element field written with a leading "/" taken as one.
// "a" and "/a" are one path.
func LegacyName(path string) string {
	return strings.ReplaceAll(strings.TrimPrefix(path, "/"), "}//", "}/")
}

// LegacyObservationPath reports whether an observation entry of protocol 1 names a path: the root, or segments with none
// empty. An entry that names no path could not bind anything and is refused rather than skipped.
func LegacyObservationPath(path string) bool {
	n := LegacyName(path)
	return !strings.HasPrefix(n, "/") && !strings.HasSuffix(n, "/") && !strings.Contains(n, "//")
}

// LegacyObservation is obs under the one name of every path.
func LegacyObservation(obs *conformance.Observation) (*conformance.Observation, *Refusal) {
	named, path, ok := obs.Renamed(LegacyName)
	if !ok {
		return nil, &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("two spellings of %q carry different coverages", path)}
	}
	return named, nil
}

// checkObservationSelectors refuses an observation entry below a planned collection whose element segment is a "{...}" that is
// none of the identities the two sides hold, in the spelling the identities are written in: `{k=1.0}` for the element `{k=1}`
// (or `{b=2,a=1}` for `{a=1,b=2}`) binds nothing, so its coverage would be dropped without a word. obs is the one the names are
// already rewritten in.
func checkObservationSelectors(obs *conformance.Observation, collPath string, identities []string) *Refusal {
	prefix := LegacyName(collPath) + "/"
	known := map[string]bool{}
	for _, id := range identities {
		known["{"+id+"}"] = true
	}
	for _, path := range obs.Paths() {
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok || !strings.HasPrefix(rest, "{") {
			continue
		}
		if seg, _, _ := strings.Cut(rest, "/"); !known[seg] {
			return &Refusal{Code: CodeRequestInvalid, Side: "observed", Detail: fmt.Sprintf("the observation entry %q names no element of %s in the spelling the elements are written in", path, collPath)}
		}
	}
	return nil
}

// checkSelectors refuses a "{...}" segment that does not name one element: more than one element of a side matches it, or
// the elements it names on the two sides hold keys of different JSON types. values are the intent and the observed value the
// segments start at.
func checkSelectors(values [2]interface{}, segments []string, path string) *Refusal {
	bad := func(side, detail string) *Refusal {
		return &Refusal{Code: CodeElementIdentity, Side: side, Detail: path + ": " + detail}
	}
	for _, seg := range segments {
		selector := strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")
		var chosen [2]map[string]interface{}
		for i, side := range []string{"intent", "observed"} {
			if !selector {
				m, _ := values[i].(map[string]interface{})
				values[i] = m[seg]
				continue
			}
			list, _ := values[i].([]interface{})
			var next interface{}
			for _, e := range list {
				m, ok := e.(map[string]interface{})
				if !ok || !matchesAllConstraints(m, seg[1:len(seg)-1]) {
					continue
				}
				if chosen[i] != nil {
					return bad(side, "the selector "+seg+" names more than one element")
				}
				chosen[i], next = m, e
			}
			values[i] = next
		}
		if chosen[0] != nil && chosen[1] != nil {
			var keys []string
			for _, part := range strings.Split(seg[1:len(seg)-1], ",") {
				key, _, _ := strings.Cut(part, "=")
				keys = append(keys, key)
			}
			if !keyTypesAgree(keys, chosen[0], chosen[1]) {
				return bad("observed", "the selector "+seg+" names keys of different types")
			}
		}
	}
	return nil
}

// checkPresence refuses a coverage entry that says the opposite of the observed value: a path covered observed whose value
// is not there, or covered absent whose value is. unobserved and unknown say nothing about the value.
func checkPresence(coverage conformance.Coverage, present bool, path string) *Refusal {
	if coverage == conformance.CoverageObserved && !present {
		return &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("%s is covered observed and is not there", path)}
	}
	if coverage == conformance.CoverageAbsent && present {
		return &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("%s is covered absent and is there", path)}
	}
	return nil
}

// legacyKeyName reports whether a protocol 1 key name can be written in the selector of an element path.
func legacyKeyName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/,={}")
}

// legacyOuter lists the prefixes of a normalized protocol 1 path that end before a "/".
func legacyOuter(path string) []string {
	var out []string
	for i, c := range path {
		if c == '/' {
			out = append(out, path[:i])
		}
	}
	return out
}

// nested names two planned paths of which one lies inside the other; outer lists the paths around a path.
func nested(paths []string, outer func(string) []string) (around, inner string, found bool) {
	planned := make(map[string]bool, len(paths))
	for _, p := range paths {
		planned[p] = true
	}
	for _, p := range paths {
		for _, a := range outer(p) {
			if planned[a] {
				return a, p, true
			}
		}
	}
	return "", "", false
}

// checkAncestors refuses an observation that says of a path what its own entry for an enclosing path denies: below a path
// recorded as not observed nothing is observed, and below one recorded unobserved or unknown nothing is proven absent either.
// An enclosing path without an entry says nothing.
func checkAncestors(obs *conformance.Observation, path string, own conformance.Coverage, ancestors []string) *Refusal {
	for _, a := range ancestors {
		c, ok := obs.Recorded(a)
		if !ok || c == conformance.CoverageObserved {
			continue
		}
		if own == conformance.CoverageObserved || (own == conformance.CoverageAbsent && c != conformance.CoverageAbsent) {
			return &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("%s is covered %s below %s, covered %s", path, own, a, c)}
		}
	}
	return nil
}

// enclosing lists the names of the paths around a protocol 1 path, the root first.
func enclosing(path string) []string {
	return append([]string{""}, legacyOuter(LegacyName(path))...)
}

// enclosingV2 lists the paths around a canonical cic-path/1 path, the root first.
func enclosingV2(path string) []string {
	segs, err := pathtext.Parse(path)
	if err != nil {
		return nil
	}
	out := []string{"$"}
	for k := 1; k < len(segs); k++ {
		if text, ferr := pathtext.Format(segs[:k]); ferr == nil {
			out = append(out, text)
		}
	}
	return out
}

// checkParents refuses a path whose parent value is present and cannot hold the next segment: a field needs an object, a
// "{...}" selector needs a list. A missing parent is not a type error; coverage judges it.
func checkParents(value interface{}, segments []string, side, path string) *Refusal {
	for i, seg := range segments {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			list, ok := value.([]interface{})
			if !ok {
				return &Refusal{Code: CodeValueType, Side: side, Detail: fmt.Sprintf("%s: a selector meets a value that is not a list", path)}
			}
			found, ok := findByConstraints(list, seg[1:len(seg)-1])
			if !ok {
				return nil
			}
			value = found
			continue
		}
		m, ok := value.(map[string]interface{})
		if !ok {
			return &Refusal{Code: CodeValueType, Side: side, Detail: fmt.Sprintf("%s: the parent of segment %d is not an object", path, i)}
		}
		value, ok = m[seg]
		if !ok {
			return nil
		}
	}
	return nil
}

// checkPath is checkParents from the root object: names[0] is the object key.
func checkPath(root materialized.MaterializedObject, names []string, side, path string) *Refusal {
	field, ok := root.Get(names[0])
	if !ok {
		return nil
	}
	value, ok := field.Value()
	if !ok {
		return nil
	}
	return checkParents(value, names[1:], side, path)
}

// listAt reads the list a collection path names: present is false when there is no value; a present value that is not a
// list, null included, is refused.
func listAt(value interface{}, found bool, side, path string) ([]interface{}, bool, *Refusal) {
	if !found {
		return nil, false, nil
	}
	list, ok := value.([]interface{})
	if !ok {
		return nil, false, &Refusal{Code: CodeValueType, Side: side, Detail: fmt.Sprintf("the %s value at %s is not a list", side, path)}
	}
	return list, true, nil
}

// judgeList judges a planned list itself, apart from its elements, so that a list that was not observed, one proven absent
// and one observed empty never read alike, and no other conforming field can hide any of them. The coverage is the
// observation's entry for the list path (none: unobserved). A verdict is recorded under the list path
//
//   - unobserved or unknown: UNOBSERVED;
//   - absent: as for any absent field (DRIFT if the intent holds the list, else OBSERVED_ABSENT);
//   - observed with no element on either side: CONFORMANT if the intent holds the list, else DRIFT;
//   - observed with an element on one side only whose element fields show no difference: DRIFT.
//
// Otherwise the element verdicts say all there is and the list gets none. onlyOneSide holds, for each identity found on one
// side only, the paths its element verdicts are recorded under.
func judgeList(
	fields map[string]conformance.FieldVerdict,
	consumed map[string]ConsumedField,
	path string,
	coverage conformance.Coverage,
	intentPresent, observedPresent bool,
	elements int,
	observedIDs []string,
	onlyOneSide [][]string,
) *Refusal {
	record := func(v conformance.FieldVerdict) {
		ids := append([]string(nil), observedIDs...)
		sort.Strings(ids)
		value := make([]interface{}, len(ids))
		for i, id := range ids {
			value[i] = id
		}
		fields[path] = v
		consumed[path] = fromCoverage(coverage, value)
	}
	switch coverage {
	case conformance.CoverageObserved:
		if !observedPresent {
			return &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("the list %s is covered observed and is not there", path)}
		}
		if elements == 0 {
			if intentPresent {
				record(conformance.VerdictConformant)
			} else {
				record(conformance.VerdictDrift)
			}
			return nil
		}
		for _, paths := range onlyOneSide {
			differs := false
			for _, p := range paths {
				if v := fields[p]; v == conformance.VerdictDrift || v == conformance.VerdictNotComparable {
					differs = true
				}
			}
			if !differs {
				record(conformance.VerdictDrift)
				return nil
			}
		}
	case conformance.CoverageAbsent:
		if observedPresent {
			return &Refusal{Code: CodeCoverageContradiction, Side: "observed", Detail: fmt.Sprintf("the list %s is covered absent and is there", path)}
		}
		record(conformance.ClassifyField(coverage, intentPresent, false))
	default:
		record(conformance.ClassifyField(coverage, intentPresent, false))
	}
	return nil
}

// identify gives the protocol 1 identity of every element of one side's list, in order, or refuses: an element must be an
// object, every key present with a string, boolean or finite number value free of the path separators "," and "/", and no
// identity may repeat.
func identify(c collection.Collection, list []interface{}, side, path string) ([]string, *Refusal) {
	bad := func(format string, a ...interface{}) *Refusal {
		return &Refusal{Code: CodeElementIdentity, Side: side, Detail: path + ": " + fmt.Sprintf(format, a...)}
	}
	ids := make([]string, len(list))
	seen := map[string]bool{}
	for i, e := range list {
		m, ok := e.(map[string]interface{})
		if !ok {
			return nil, bad("element %d is not an object", i)
		}
		for _, k := range c.Keys {
			switch m[k].(type) {
			case nil, []interface{}, map[string]interface{}:
				return nil, bad("element %d has no scalar value for the key %q", i, k)
			}
			if display, ok := collection.GoDisplay(m[k]); !ok || strings.ContainsAny(display, ",/") {
				return nil, bad("element %d: the key %q cannot be written in a path", i, k)
			}
		}
		id := c.ElementKey(e)
		if id == "" || seen[id] {
			return nil, bad("element %d has no identity of its own", i)
		}
		seen[id] = true
		ids[i] = id
	}
	return ids, nil
}

// keyTypesAgree reports whether two elements of one identity hold keys of the same JSON types: 100 and "100" read alike in a
// protocol 1 identity and are not the same key.
func keyTypesAgree(keys []string, a, b map[string]interface{}) bool {
	kind := func(v interface{}) int {
		switch v.(type) {
		case string:
			return 1
		case bool:
			return 2
		}
		return 3
	}
	for _, k := range keys {
		if kind(a[k]) != kind(b[k]) {
			return false
		}
	}
	return true
}
