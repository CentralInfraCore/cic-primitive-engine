package plan

import (
	"math"
	"reflect"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
)

// The protocol 1 path resolver and its helpers, at their edges (r6 survivors: every guard of resolvePath, resolveIn, findByConstraints,
// elementKeys and scalarCoverage could be switched off without a test failing).
func TestLegacyResolverEdges(t *testing.T) {
	list := []interface{}{
		"not a map",
		map[string]interface{}{"k": "a", "j": "x", "f": 1},
		map[string]interface{}{"k": "b", "j": "y", "f": map[string]interface{}{"g": 2}},
	}
	root := intentObject(t, map[string]interface{}{"a": map[string]interface{}{"b": 7}, "l": list, "n": 1})
	for _, c := range []struct {
		path string
		want interface{}
		ok   bool
	}{
		{"n", 1, true}, {"/n", 1, true}, {"n/", 1, true}, {"a/b", 7, true}, {"/a/b", 7, true}, {"a//b", 7, true},
		{"", nil, false}, {"/", nil, false}, {"//", nil, false}, {"x", nil, false}, {"a/x", nil, false}, {"n/x", nil, false},
		{"l/{k=a}/f", 1, true}, {"l/{k=b}/f/g", 2, true}, {"l/{k=b,j=y}/f/g", 2, true}, {"l/{k=b,j=x}/f", nil, false}, {"l/{k=c}/f", nil, false},
		{"l/{k=a}/zz", nil, false}, {"l/{k=c}", nil, false}, {"l/{k=a}", list[1], true}, {"a/{k=a}/f", nil, false}, {"l/{k=a", nil, false},
	} {
		got, ok := resolvePath(root, c.path)
		if ok != c.ok || (ok && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("resolvePath(%q) = %v, %v; want %v, %v", c.path, got, ok, c.want, c.ok)
		}
	}
	// an element that is not a map is skipped, and the search goes on
	if got, ok := findByConstraints(list, "k=a"); !ok || got.(map[string]interface{})["f"] != 1 {
		t.Errorf("findByConstraints skips a non-map element: %v %v", got, ok)
	}
	if _, ok := findByConstraints(list, "k=a,j=y"); ok {
		t.Error("findByConstraints needs every pair")
	}
	// segments: an empty one is skipped, and the walk goes on
	if got, ok := resolveIn(map[string]interface{}{"a": map[string]interface{}{"b": 3}}, "a//b/"); !ok || got != 3 {
		t.Errorf("resolveIn with empty segments: %v %v", got, ok)
	}
	if got, ok := resolveIn(7, ""); !ok || got != 7 {
		t.Errorf("resolveIn of nothing is the value itself: %v %v", got, ok)
	}
}

func TestElementKeysAndScalarCoverageEdges(t *testing.T) {
	cp := CollectionPlan{Path: "l", Collection: collection.Collection{Topology: collection.TopologyMap, Keys: []string{"k"}}}
	elem := func(k interface{}) map[string]interface{} { return map[string]interface{}{"k": k} }
	intent := intentObject(t, map[string]interface{}{"x": 1})                                                 // no list at all
	observed := intentObject(t, map[string]interface{}{"l": []interface{}{elem("a"), elem(math.NaN()), "s"}}) // a list with an element without identity (a non-finite key)
	if got := elementKeys(intent, observed, cp); !reflect.DeepEqual(got, []string{"k=a"}) {
		t.Errorf("elementKeys with the list on the second root only: %v", got)
	}
	if got := elementKeys(observed, intent, cp); !reflect.DeepEqual(got, []string{"k=a"}) {
		t.Errorf("elementKeys with the list on the first root only: %v", got)
	}
	notList := intentObject(t, map[string]interface{}{"l": "text"})
	if got := elementKeys(notList, observed, cp); !reflect.DeepEqual(got, []string{"k=a"}) {
		t.Errorf("elementKeys with a first value that is no list: %v", got)
	}
	if got := elementKeys(intent, intent, cp); len(got) != 0 {
		t.Errorf("elementKeys of no list: %v", got)
	}

	obs := conformance.NewObservation()
	for _, p := range []string{"a", "a/b", "{x}", "/", "m"} {
		obs.Set(LegacyName(p), conformance.CoverageAbsent)
	}
	withEvidence := objectFromValue(t, map[string]interface{}{"n": 1, "m": 2}, func(k string, v interface{}) materialized.FieldEvidence {
		if k == "n" {
			return materialized.NewObservationFieldEvidence(conformance.CoverageObserved, v)
		}
		return materialized.NewIntentFieldEvidence(materialized.NewAuthoredIntentEvidence(v, true)) // an intent field has no coverage of its own
	})
	for _, c := range []struct {
		path string
		want conformance.Coverage
	}{
		{"n", conformance.CoverageObserved}, {"/n", conformance.CoverageObserved}, // the root's own evidence is authoritative
		{"m", conformance.CoverageAbsent},      // a field without a coverage of its own: the list
		{"zz", conformance.CoverageUnobserved}, // a field the root does not have: the list, which knows nothing of it
		{"a/b", conformance.CoverageAbsent}, {"{x}", conformance.CoverageAbsent}, {"/", conformance.CoverageAbsent},
	} {
		if got := scalarCoverage(withEvidence, c.path, obs); got != c.want {
			t.Errorf("scalarCoverage(%q) = %q; want %q", c.path, got, c.want)
		}
	}
	// a path that names a deeper field is never the root's own evidence, even when its first name has one
	obs2 := conformance.NewObservation()
	obs2.Set(LegacyName("n/x"), conformance.CoverageAbsent)
	if got := scalarCoverage(withEvidence, "n/x", obs2); got != conformance.CoverageAbsent {
		t.Errorf("scalarCoverage of a deeper path: %q", got)
	}
}

// A field whose own name holds a slash or a brace is not a plain field: its coverage is the list's, never the root's own evidence (r6 survivors).
func TestScalarCoverageOfAnOddlyNamedField(t *testing.T) {
	root := objectFromValue(t, map[string]interface{}{"a/b": 1, "{x}": 2}, func(_ string, v interface{}) materialized.FieldEvidence {
		return materialized.NewObservationFieldEvidence(conformance.CoverageObserved, v)
	})
	obs := conformance.NewObservation()
	for _, p := range []string{"a/b", "{x}"} {
		obs.Set(LegacyName(p), conformance.CoverageAbsent)
		if got := scalarCoverage(root, p, obs); got != conformance.CoverageAbsent {
			t.Errorf("scalarCoverage(%q) = %q; want the list's absent", p, got)
		}
	}
}

// A field without a value is skipped by the number check, and the check goes on with the fields after it (r6 survivor).
func TestCheckNumbersGoesPastAFieldWithoutAValue(t *testing.T) {
	root := objectFromValue(t, map[string]interface{}{"a": 1, "b": math.NaN(), "c": 3}, func(k string, v interface{}) materialized.FieldEvidence {
		if k == "a" {
			return materialized.NewObservationFieldEvidence(conformance.CoverageUnobserved, v) // no value of its own
		}
		return materialized.NewObservationFieldEvidence(conformance.CoverageObserved, v)
	})
	clean := intentObject(t, map[string]interface{}{"x": 1})
	r := checkNumbers(clean, root)
	if r == nil || r.Code != CodeRequestInvalid || r.Side != "observed" {
		t.Fatalf("a non-finite number after a valueless field: %+v", r)
	}
	if r := checkNumbers(clean, clean); r != nil {
		t.Fatalf("clean state refused: %+v", r)
	}
}
