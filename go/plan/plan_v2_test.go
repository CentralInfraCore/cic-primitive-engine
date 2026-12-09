package plan

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
)

// objectOf builds an object whose every field is authored (intent side) or carries the coverage the observation names (observed).
func objectOf(t *testing.T, v map[string]interface{}, obs *conformance.Observation, observed bool) materialized.MaterializedObject {
	t.Helper()
	fields := map[string]materialized.MaterializedField{}
	keys := map[string]struct{}{}
	for k, val := range v {
		keys[k] = struct{}{}
		var ev materialized.FieldEvidence
		if observed {
			cov := conformance.CoverageObserved
			if _, isList := val.([]interface{}); !isList {
				cov = obs.Coverage("$." + k)
			}
			ev = materialized.NewObservationFieldEvidence(cov, val)
		} else {
			ev = materialized.NewIntentFieldEvidence(materialized.NewAuthoredIntentEvidence(val, true))
		}
		fields[k] = materialized.MaterializedField{Capability: materialized.CapabilityImplemented, Evidence: ev}
	}
	o, err := materialized.NewMaterializedObject(fields, keys)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

type pair struct {
	ID     string           `json:"id"`
	Keys   []elemid.KeySpec `json:"keys"`
	Intent []interface{}    `json:"intent"`
	Obs    []interface{}    `json:"observed"`
	Expect struct {
		Refusal *struct{ Code, Side string } `json:"refusal"`
		NotConf bool                         `json:"not_conformant"`
	} `json:"protocol2_expect"`
}

func decode(t *testing.T, raw []byte, v interface{}) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatal(err)
	}
}

// runPair evaluates one pair at the plan level, observing every element field of both lists.
func runPair(t *testing.T, p pair, intent, observed []interface{}) (ObjectVerdict, *Refusal) {
	t.Helper()
	obs := conformance.NewObservation()
	obs.Set("$.tags", conformance.CoverageObserved)
	for _, side := range [][]interface{}{intent, observed} {
		res := elemid.Identities(p.Keys, side, elemid.ProfilePoC)
		for _, id := range res.Identities {
			path, ok := elementPath("$.tags", id, "value")
			if !ok {
				t.Fatalf("no path for %s", id)
			}
			obs.Set(path, conformance.CoverageAbsent)
		}
	}
	for _, id := range elemid.Identities(p.Keys, observed, elemid.ProfilePoC).Identities {
		if path, ok := elementPath("$.tags", id, "value"); ok {
			obs.Set(path, conformance.CoverageObserved)
		}
	}
	cp := ConformancePlanV2{Collections: []CollectionPlanV2{{Path: "$.tags", Keys: p.Keys, Elements: []FieldPlan{{Path: "$.value", Compare: conformance.CompareExact}}}}}
	return EvaluateV2(objectOf(t, map[string]interface{}{"tags": intent}, obs, false), objectOf(t, map[string]interface{}{"tags": observed}, obs, true), obs, cp, elemid.ProfilePoC)
}

// The seven asymmetric pairs, each under both orders of both lists.
func TestTheAsymmetricPairsUnderProtocol2(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/elemid/verdict-pairs.json")
	if err != nil {
		t.Fatal(err)
	}
	var pairs []pair
	decode(t, raw, &pairs)
	if len(pairs) != 7 {
		t.Fatalf("%d pairs", len(pairs))
	}
	rev := func(l []interface{}) []interface{} {
		out := make([]interface{}, len(l))
		for i := range l {
			out[len(l)-1-i] = l[i]
		}
		return out
	}
	for _, p := range pairs {
		for _, in := range [][]interface{}{p.Intent, rev(p.Intent)} {
			for _, ob := range [][]interface{}{p.Obs, rev(p.Obs)} {
				v, r := runPair(t, p, in, ob)
				switch {
				case p.Expect.Refusal != nil:
					if r == nil || r.Code != p.Expect.Refusal.Code || r.Side != p.Expect.Refusal.Side {
						t.Errorf("%s: got %+v %v, want refusal %+v", p.ID, v.Object, r, p.Expect.Refusal)
					}
				case p.Expect.NotConf:
					if r != nil || v.Object == ObjectConformant {
						t.Errorf("%s: got %v %v, want not conformant", p.ID, v.Object, r)
					}
				}
			}
		}
	}
}

// A list that matches by identity is CONFORMANT in any order; a changed value is DRIFT; the paths are ADR 0006 texts.
func TestKeyedListMatchingIsOrderIndependent(t *testing.T) {
	keys := []elemid.KeySpec{{Name: "key", Type: "string"}}
	a := []interface{}{map[string]interface{}{"key": "env", "value": "prod"}, map[string]interface{}{"key": "owner", "value": "net"}}
	b := []interface{}{a[1], a[0]}
	p := pair{Keys: keys}
	for _, ob := range [][]interface{}{a, b} {
		v, r := runPair(t, p, a, ob)
		if r != nil || v.Object != ObjectConformant {
			t.Fatalf("got %v %v", v.Object, r)
		}
		if _, ok := v.Fields[`$.tags[{key="env"}].value`]; !ok || len(v.Fields) != 2 {
			t.Fatalf("paths: %v", v.Fields)
		}
	}
	drift := []interface{}{map[string]interface{}{"key": "env", "value": "dev"}, a[1]}
	v, r := runPair(t, p, a, drift)
	if r != nil || v.Object != ObjectDrift || v.Fields[`$.tags[{key="env"}].value`] != conformance.VerdictDrift {
		t.Fatalf("got %v %v %v", v.Object, v.Fields, r)
	}
}

// Scalars use the same classification as protocol 1, over canonical field paths.
func TestScalarsAndPlanValidation(t *testing.T) {
	obs := conformance.NewObservation()
	obs.Set("$.cidr_block", conformance.CoverageObserved)
	intent := objectOf(t, map[string]interface{}{"cidr_block": "10.0.0.0/16"}, obs, false)
	observed := objectOf(t, map[string]interface{}{"cidr_block": "10.0.0.0/16"}, obs, true)
	v, r := EvaluateV2(intent, observed, obs, ConformancePlanV2{Scalars: []FieldPlan{{Path: "$.cidr_block", Compare: conformance.CompareExact}}}, elemid.ProfilePoC)
	if r != nil || v.Object != ObjectConformant {
		t.Fatalf("%v %v", v.Object, r)
	}
	for name, bad := range map[string]ConformancePlanV2{
		"legacy slash path":        {Scalars: []FieldPlan{{Path: "/cidr_block", Compare: conformance.CompareExact}}},
		"selector in a scalar":     {Scalars: []FieldPlan{{Path: `$.t[{k="a"}]`, Compare: conformance.CompareExact}}},
		"root only":                {Scalars: []FieldPlan{{Path: "$", Compare: conformance.CompareExact}}},
		"invalid compare":          {Scalars: []FieldPlan{{Path: "$.a", Compare: "garbage"}}},
		"repeated path":            {Scalars: []FieldPlan{{Path: "$.a", Compare: conformance.CompareExact}, {Path: "$.a", Compare: conformance.CompareExact}}},
		"collection without a key": {Collections: []CollectionPlanV2{{Path: "$.t", Elements: nil}}},
	} {
		if _, r := EvaluateV2(intent, observed, obs, bad, elemid.ProfilePoC); r == nil || r.Code != CodePlanInvalid {
			t.Errorf("%s: %v", name, r)
		}
	}
}

// For a path of more than one name the observation list decides the coverage; the observed root's own evidence of the first name
// is not the coverage of a field below it (r6 survivor: the single-name rule could be applied to every path).
func TestCoverageOfANestedPathComesFromTheObservation(t *testing.T) {
	obs := conformance.NewObservation()
	obs.Set("$.a.b", conformance.CoverageUnobserved)
	intent := objectOf(t, map[string]interface{}{"a": map[string]interface{}{"b": 1}}, obs, false)
	// the root's own claim about "a" is observed: it says nothing about the coverage of $.a.b, which the list names
	fields := map[string]materialized.MaterializedField{"a": {Capability: materialized.CapabilityImplemented,
		Evidence: materialized.NewObservationFieldEvidence(conformance.CoverageObserved, map[string]interface{}{"b": 1})}}
	observed, err := materialized.NewMaterializedObject(fields, map[string]struct{}{"a": {}})
	if err != nil {
		t.Fatal(err)
	}
	v, r := EvaluateV2(intent, observed, obs, ConformancePlanV2{Scalars: []FieldPlan{{Path: "$.a.b", Compare: conformance.CompareExact}}}, elemid.ProfilePoC)
	if r != nil {
		t.Fatalf("refused: %+v", r)
	}
	if v.Fields["$.a.b"] != conformance.VerdictUnobserved {
		t.Fatalf("fields %v; the entry of $.a.b is unobserved", v.Fields)
	}
	// and a single name does follow the root's own evidence (the observation list is only the fallback)
	obs2 := conformance.NewObservation()
	obs2.Set("$.a", conformance.CoverageObserved)
	v, r = EvaluateV2(objectOf(t, map[string]interface{}{"a": 1}, obs2, false), func() materialized.MaterializedObject {
		o, err := materialized.NewMaterializedObject(map[string]materialized.MaterializedField{"a": {Capability: materialized.CapabilityImplemented,
			Evidence: materialized.NewObservationFieldEvidence(conformance.CoverageUnobserved, 1)}}, map[string]struct{}{"a": {}})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}(), obs2, ConformancePlanV2{Scalars: []FieldPlan{{Path: "$.a", Compare: conformance.CompareExact}}}, elemid.ProfilePoC)
	if r != nil || v.Fields["$.a"] != conformance.VerdictUnobserved {
		t.Fatalf("single name: %+v %+v", v.Fields, r)
	}
}
