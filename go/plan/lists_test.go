package plan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
)

// A list verdict consumes the identities of the observed list, sorted: the observation digest binds which elements were
// seen, in a deterministic order, whatever the intent holds.
func TestListVerdictConsumesTheObservedIdentities(t *testing.T) {
	element := func(k string) interface{} { return map[string]interface{}{"k": k} }
	intent := map[string]interface{}{"l": []interface{}{element("z")}}
	observed := map[string]interface{}{"l": []interface{}{element("d"), element("b"), element("c"), element("a")}}
	obs := conformance.NewObservation()
	obs.Set("/l", conformance.CoverageObserved)
	v1 := ConformancePlan{Collections: []CollectionPlan{{Path: "/l",
		Collection: collection.Collection{Topology: collection.TopologyMap, Keys: []string{"k"}},
		Elements:   []FieldPlan{{Path: "v", Compare: conformance.CompareExact}}}}}
	obs2 := conformance.NewObservation()
	obs2.Set("$.l", conformance.CoverageObserved)
	v2 := ConformancePlanV2{Collections: []CollectionPlanV2{{Path: "$.l", Keys: []elemid.KeySpec{{Name: "k", Type: "string"}},
		Elements: []FieldPlan{{Path: "$.v", Compare: conformance.CompareExact}}}}}
	for range 20 {
		first := Evaluate(intentObject(t, intent), observedObject(t, observed, obs), obs, v1)
		got, ok := first.Consumed["/l"].Value()
		if !ok || !reflect.DeepEqual(got, []interface{}{"k=a", "k=b", "k=c", "k=d"}) {
			t.Fatalf("protocol 1 consumed %v %v", got, ok)
		}
		second, r := EvaluateV2(intentObject(t, intent), observedObject(t, observed, obs2), obs2, v2, elemid.ProfileADR)
		if r != nil {
			t.Fatal(r)
		}
		got, ok = second.Consumed["$.l"].Value()
		if !ok || !reflect.DeepEqual(got, []interface{}{`[{k="a"}]`, `[{k="b"}]`, `[{k="c"}]`, `[{k="d"}]`}) {
			t.Fatalf("protocol 2 consumed %q %v", got, ok)
		}
	}
}

// Evaluate has no way to return a refusal, so a refused input must not come back as a verdict.
func TestEvaluatePanicsOnARefusedInput(t *testing.T) {
	obs := conformance.NewObservation()
	plan := ConformancePlan{Scalars: []FieldPlan{{Path: "/o/p", Compare: conformance.CompareExact}}}
	object := map[string]interface{}{"o": "text"}
	if _, r := EvaluateChecked(intentObject(t, object), observedObject(t, object, obs), obs, plan); r == nil || r.Code != CodeValueType {
		t.Fatalf("refusal %v", r)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("Evaluate returned from a refused input")
		}
	}()
	Evaluate(intentObject(t, object), observedObject(t, object, obs), obs, plan)
}

// A root value that was withheld has no type: planning a field below it is no type error, its coverage judges it.
func TestAWithheldParentIsNoTypeError(t *testing.T) {
	observed, err := materialized.NewMaterializedObject(map[string]materialized.MaterializedField{
		"o": {Capability: materialized.CapabilityImplemented, Evidence: materialized.NewObservationFieldEvidence(conformance.CoverageUnobserved, nil)},
	}, map[string]struct{}{"o": {}})
	if err != nil {
		t.Fatal(err)
	}
	obs := conformance.NewObservation()
	cp := ConformancePlan{Scalars: []FieldPlan{{Path: "/o/p", Compare: conformance.CompareExact}}}
	v, r := EvaluateChecked(intentObject(t, map[string]interface{}{"o": map[string]interface{}{"p": "x"}}), observed, obs, cp)
	if r != nil || v.Fields["/o/p"] != conformance.VerdictUnobserved {
		t.Fatalf("%v %v", v.Fields, r)
	}
}

// Keys of different JSON types are different keys, also where a library caller can write them alike: a number written as
// "true" is not the boolean true, and one written as "a" is not the string "a".
func TestKeysOfDifferentTypesDisagree(t *testing.T) {
	key := func(v interface{}) map[string]interface{} { return map[string]interface{}{"k": v} }
	for name, pair := range map[string][2]interface{}{
		"number and boolean": {json.Number("true"), true},
		"number and string":  {json.Number("a"), "a"},
		"string and boolean": {"true", true},
	} {
		if keyTypesAgree([]string{"k"}, key(pair[0]), key(pair[1])) {
			t.Errorf("%s: read as keys of one type", name)
		}
	}
	for _, same := range []interface{}{"a", true, json.Number("1")} {
		if !keyTypesAgree([]string{"k"}, key(same), key(same)) {
			t.Errorf("%v: a key disagrees with itself", same)
		}
	}
}

// A protocol 2 path that is not valid UTF-8 is no path: read leniently it would name two things.
func TestAPlanPathThatIsNotUTF8IsRefused(t *testing.T) {
	cp := ConformancePlanV2{Scalars: []FieldPlan{{Path: "$.a\xff", Compare: conformance.CompareExact}}}
	if r := cp.Validate(); r == nil || r.Code != CodePlanInvalid {
		t.Fatalf("refusal %v", r)
	}
}

// An element that is not an object is named as that, not as one that lacks a key.
func TestAnElementThatIsNotAnObjectIsNamed(t *testing.T) {
	c := collection.Collection{Topology: collection.TopologyMap, Keys: []string{"k"}}
	if _, r := identify(c, []interface{}{1}, "intent", "t"); r == nil || !strings.Contains(r.Detail, "not an object") {
		t.Fatalf("refusal %v", r)
	}
}

// the command refuses an unknown comparator while it reads the request; a library caller meets the plan validation
func TestAnUnknownElementComparatorIsRefused(t *testing.T) {
	cp := ConformancePlanV2{Collections: []CollectionPlanV2{{
		Path:     "$.l",
		Keys:     []elemid.KeySpec{{Name: "k", Type: "string"}},
		Elements: []FieldPlan{{Path: "$.v", Compare: "fuzzy"}},
	}}}
	if r := cp.Validate(); r == nil || r.Code != CodePlanInvalid || !strings.Contains(r.Detail, "compare type") {
		t.Fatalf("refusal %v", r)
	}
}

// the root is not a field path; it is refused as that, not only by the later nesting rule
func TestTheRootIsNoPlannedPath(t *testing.T) {
	cp := ConformancePlanV2{Scalars: []FieldPlan{{Path: "$", Compare: "exact"}}}
	if r := cp.Validate(); r == nil || r.Code != CodePlanInvalid || !strings.Contains(r.Detail, "not a canonical field path") {
		t.Fatalf("refusal %v", r)
	}
}

// A selector segment is accepted only as "{" + an identity + "}": a segment that ends in a multi-byte character, or has no
// closing brace, binds nothing and is refused, in the same way in both languages.
func TestObservationSelectorIsTheIdentityBetweenBraces(t *testing.T) {
	refused := func(identities []string, entry string) bool {
		obs := conformance.NewObservation()
		obs.Set(entry, conformance.CoverageObserved)
		r := checkObservationSelectors(obs, "/l", identities)
		return r != nil && r.Code == CodeRequestInvalid && r.Side == "observed"
	}
	for _, id := range []string{"a", "1", "-0.0", "k=1"} {
		seg := "{" + strings.Repeat("x", len(id)-1) + "\u00e9"
		for _, entry := range []string{"l/" + seg + "/v", "l/" + seg} {
			if !refused([]string{id}, entry) {
				t.Errorf("%q against %q was not refused", entry, id)
			}
		}
	}
	for _, entry := range []string{"l/{k=1X/v", "l/{k=1X", "l/{k=1"} {
		if !refused([]string{"k=1"}, entry) || !refused([]string{"1"}, entry) {
			t.Errorf("%q was not refused", entry)
		}
	}
	if refused([]string{"k=1"}, "l/{k=1}") || refused([]string{"k=1"}, "l/{k=1}/v") || refused([]string{"k=\u00e9"}, "l/{k=\u00e9}/v") {
		t.Error("the spelling of an identity was refused")
	}
	if !refused([]string{"k=1"}, "l/{k=1.0}/v") {
		t.Error("another spelling was accepted")
	}
}

// With several offending entries the refusal names the first in sorted order, every time.
func TestObservationSelectorRefusalNamesTheFirstEntryInOrder(t *testing.T) {
	obs := conformance.NewObservation()
	for _, e := range []string{"l/{k=9", "l/{k=3", "l/{k=7", "l/{k=1", "l/{k=5"} {
		obs.Set(e, conformance.CoverageObserved)
	}
	for range 50 {
		r := checkObservationSelectors(obs, "/l", []string{"k=2"})
		if r == nil || !strings.Contains(r.Detail, `"l/{k=1"`) {
			t.Fatalf("refusal %v", r)
		}
	}
}
