package plan

import (
	"fmt"
	"sort"
	"strings"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/pathtext"
)

// Protocol 2 evaluation: the same classification as Evaluate (conformance.ClassifyFieldValue, fromCoverage), but over paths in
// the ADR 0006 grammar (cic-path/1) and with elements identified by the typed, injective identity of go/elemid (cic-elemid/1).
// Nothing of the comparison or of the coverage rules is reimplemented here: only how a path is read and how an element is
// found. The legacy Evaluate (protocol 1) is untouched.

// PathScheme and IdentityScheme are the names of the protocol 2 path and identity grammars.
const (
	// PathScheme is the path grammar of protocol 2.
	PathScheme = "cic-path/1"
	// IdentityScheme is the element identity of protocol 2.
	IdentityScheme = elemid.Contract
)

// Codes of a refused v2 plan or evaluation (the element-identity codes are those of go/elemid).
const (
	// CodePlanInvalid: the plan is malformed.
	CodePlanInvalid = "E_PLAN_INVALID"
)

// CollectionPlanV2 is a keyed list: its path (ADR 0006 field segments only), its typed key declaration in the schema's order, and
// the per-element field plans (paths of fields relative to the element, written as "$.name").
type CollectionPlanV2 struct {
	Path     string
	Keys     []elemid.KeySpec
	Elements []FieldPlan
}

// ConformancePlanV2 is the protocol 2 plan: scalar field plans ("$.name") and keyed collections.
type ConformancePlanV2 struct {
	Scalars     []FieldPlan
	Collections []CollectionPlanV2
}

// Refusal is a refused plan or request: the code, and where the fault is.
type Refusal struct {
	// Code is the refusal code.
	Code string
	// Side is "intent", "observed" or "" (the plan).
	Side string
	// Detail is informational; the code, not the detail, is the contract.
	Detail string
}

// Error renders the refusal.
func (r *Refusal) Error() string {
	return fmt.Sprintf("%s (%s): %s", r.Code, r.Side, r.Detail)
}

// fieldNames reads a path of ADR 0006 field segments only ("$.a.b") and returns the names.
func fieldNames(path string) ([]string, bool) {
	segs, err := pathtext.Parse(path)
	if err != nil || len(segs) == 0 {
		return nil, false
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		if s.IsItem {
			return nil, false
		}
		names[i] = s.Field
	}
	return names, true
}

// Validate checks the plan without panicking: every path is the strict canonical text of field segments, no path repeats, the
// compare types are valid and every collection declares a key.
func (cp ConformancePlanV2) Validate() *Refusal {
	bad := func(format string, a ...interface{}) *Refusal {
		return &Refusal{Code: CodePlanInvalid, Detail: fmt.Sprintf(format, a...)}
	}
	seen := map[string]bool{}
	for _, fp := range cp.Scalars {
		if _, ok := fieldNames(fp.Path); !ok {
			return bad("scalar path %q is not a canonical field path", fp.Path)
		}
		if !fp.Compare.Valid() {
			return bad("invalid compare type %q at %q", string(fp.Compare), fp.Path)
		}
		if seen[fp.Path] {
			return bad("path %q is planned twice", fp.Path)
		}
		seen[fp.Path] = true
	}
	for _, c := range cp.Collections {
		if _, ok := fieldNames(c.Path); !ok {
			return bad("collection path %q is not a canonical field path", c.Path)
		}
		if seen[c.Path] {
			return bad("path %q is planned twice", c.Path)
		}
		seen[c.Path] = true
		if len(c.Keys) == 0 {
			return bad("collection %q declares no key", c.Path)
		}
		inner := map[string]bool{}
		for _, ef := range c.Elements {
			if _, ok := fieldNames(ef.Path); !ok {
				return bad("element path %q of %q is not a canonical field path", ef.Path, c.Path)
			}
			if !ef.Compare.Valid() {
				return bad("invalid compare type %q at %q", string(ef.Compare), ef.Path)
			}
			if inner[ef.Path] {
				return bad("element path %q of %q is planned twice", ef.Path, c.Path)
			}
			inner[ef.Path] = true
		}
	}
	return nil
}

// walk follows field names through nested objects; ok is false when a name is missing or a value is not an object.
func walk(v interface{}, names []string) (interface{}, bool) {
	for _, n := range names {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil, false
		}
		v, ok = m[n]
		if !ok {
			return nil, false
		}
	}
	return v, true
}

// resolveV2 resolves a field path against a materialized object: the first name is the object key.
func resolveV2(root materialized.MaterializedObject, names []string) (interface{}, bool) {
	field, ok := root.Get(names[0])
	if !ok {
		return nil, false
	}
	v, ok := field.Value()
	if !ok {
		return nil, false
	}
	return walk(v, names[1:])
}

// scalarCoverageV2 is scalarCoverage for a protocol 2 path: for a single-name path the observed root's own evidence is
// authoritative when it carries a coverage, the observation list is the fallback.
func scalarCoverageV2(observed materialized.MaterializedObject, path string, names []string, obs *conformance.Observation) conformance.Coverage {
	if len(names) == 1 {
		if field, ok := observed.Get(names[0]); ok {
			if c, ok := field.Evidence.Coverage(); ok {
				return c
			}
		}
	}
	return obs.Coverage(path)
}

// elementsOf reads the elements of a keyed list: none when the list is absent or not a list.
func elementsOf(root materialized.MaterializedObject, names []string) []interface{} {
	v, ok := resolveV2(root, names)
	if !ok {
		return nil
	}
	list, _ := v.([]interface{})
	return list
}

// EvaluateV2 produces the object verdict under the protocol 2 plan. The element identities of the intent list and of the observed
// list are checked SEPARATELY and BEFORE any comparison (a duplicate, a missing or null key, a wrong key type, a value outside the
// profile refuse the whole request); the elements then correspond by the byte equality of their identity text.
func EvaluateV2(
	intent, observed materialized.MaterializedObject,
	obs *conformance.Observation,
	cp ConformancePlanV2,
	profile elemid.Profile,
) (ObjectVerdict, *Refusal) {
	if r := cp.Validate(); r != nil {
		return ObjectVerdict{}, r
	}
	fields := make(map[string]conformance.FieldVerdict)
	consumed := make(map[string]ConsumedField)

	for _, fp := range cp.Scalars {
		names, _ := fieldNames(fp.Path)
		coverage := scalarCoverageV2(observed, fp.Path, names, obs)
		iv, iPresent := resolveV2(intent, names)
		ov, _ := resolveV2(observed, names)
		fields[fp.Path] = conformance.ClassifyFieldValue(coverage, iPresent, iv, ov, fp.Compare)
		consumed[fp.Path] = fromCoverage(coverage, ov)
	}

	for _, coll := range cp.Collections {
		names, _ := fieldNames(coll.Path)
		sides := map[string]map[string]map[string]interface{}{}
		for _, side := range []struct {
			name string
			root materialized.MaterializedObject
		}{{"intent", intent}, {"observed", observed}} {
			list := elementsOf(side.root, names)
			res := elemid.Identities(coll.Keys, list, profile)
			if res.Code != "" {
				return ObjectVerdict{}, &Refusal{Code: res.Code, Side: side.name, Detail: fmt.Sprintf("the %s list at %s", side.name, coll.Path)}
			}
			byID := make(map[string]map[string]interface{}, len(list))
			for i, id := range res.Identities {
				byID[id], _ = list[i].(map[string]interface{})
			}
			sides[side.name] = byID
		}
		ids := map[string]struct{}{}
		for _, m := range sides {
			for id := range m {
				ids[id] = struct{}{}
			}
		}
		sorted := make([]string, 0, len(ids))
		for id := range ids {
			sorted = append(sorted, id)
		}
		sort.Strings(sorted)
		for _, id := range sorted {
			for _, ef := range coll.Elements {
				path, ok := elementPath(coll.Path, id, ef.Path)
				if !ok {
					return ObjectVerdict{}, &Refusal{Code: CodePlanInvalid, Detail: fmt.Sprintf("no canonical path for %s %s %s", coll.Path, id, ef.Path)}
				}
				enames, _ := fieldNames(ef.Path)
				iv, iPresent := walk(map[string]interface{}(sides["intent"][id]), enames)
				ov, _ := walk(map[string]interface{}(sides["observed"][id]), enames)
				coverage := obs.Coverage(path)
				fields[path] = conformance.ClassifyFieldValue(coverage, iPresent, iv, ov, ef.Compare)
				consumed[path] = fromCoverage(coverage, ov)
			}
		}
	}
	return ObjectVerdict{Object: aggregate(fields), Fields: fields, Consumed: consumed}, nil
}

// elementPath is the canonical path of an element field: the list path, the identity selector, the element field names.
func elementPath(collPath, identity, elementFieldPath string) (string, bool) {
	segs, err := pathtext.Parse(collPath + identity)
	if err != nil {
		return "", false
	}
	rest, ok := fieldNames(elementFieldPath)
	if !ok {
		return "", false
	}
	for _, n := range rest {
		segs = append(segs, pathtext.Seg{Field: n})
	}
	text, ferr := pathtext.Format(segs)
	if ferr != nil || !strings.HasPrefix(text, collPath) {
		return "", false
	}
	return text, true
}
