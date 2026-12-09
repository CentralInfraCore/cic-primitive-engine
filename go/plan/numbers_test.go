package plan_test

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/canonical"
	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
)

func numberObject(t *testing.T, value interface{}, intent bool) materialized.MaterializedObject {
	t.Helper()
	evidence := materialized.NewObservationFieldEvidence(conformance.CoverageObserved, value)
	if intent {
		evidence = materialized.NewIntentFieldEvidence(materialized.NewAuthoredIntentEvidence(value, true))
	}
	object, err := materialized.NewMaterializedObject(map[string]materialized.MaterializedField{
		"a": {Capability: materialized.CapabilityImplemented, Evidence: evidence},
	}, map[string]struct{}{"a": {}})
	if err != nil {
		t.Fatal(err)
	}
	return object
}

// A number no evaluation accepts is a refusal of the library, not a verdict and not a panic, on either side and in both
// protocols, wherever it is.
func TestTheLibraryRefusesAnUnacceptableNumber(t *testing.T) {
	bad := map[string]interface{}{"NaN": math.NaN(), "+Inf": math.Inf(1), "-Inf": math.Inf(-1), "float32 NaN": float32(math.NaN()),
		"overflow": json.Number("1e400"), "underflow": json.Number("1e-400"), "NaN literal": json.Number("NaN")}
	shapes := map[string]func(interface{}) interface{}{
		"scalar": func(v interface{}) interface{} { return v },
		"nested": func(v interface{}) interface{} { return map[string]interface{}{"b": []interface{}{1, v}} },
		"list key": func(v interface{}) interface{} {
			return []interface{}{map[string]interface{}{"k": v, "v": "x"}}
		},
	}
	keyed := plan.ConformancePlan{Collections: []plan.CollectionPlan{{Path: "a", Collection: collection.Collection{Topology: collection.TopologyMap, Keys: []string{"k"}}, Elements: []plan.FieldPlan{{Path: "v", Compare: conformance.CompareExact}}}}}
	for name, v := range bad {
		for shape, wrap := range shapes {
			for _, compare := range []conformance.CompareType{conformance.CompareExact, conformance.CompareNumeric} {
				cp := plan.ConformancePlan{Scalars: []plan.FieldPlan{{Path: "a", Compare: compare}}}
				if shape == "list key" {
					cp = keyed
				}
				for _, side := range []string{"intent", "observed"} {
					in, obs := interface{}(1), interface{}(1)
					if side == "intent" {
						in = wrap(v)
					} else {
						obs = wrap(v)
					}
					seen := conformance.NewObservation()
					seen.Set("a", conformance.CoverageObserved)
					_, r := plan.EvaluateChecked(numberObject(t, in, true), numberObject(t, obs, false), seen, cp)
					if r == nil || r.Code != plan.CodeRequestInvalid || r.Side != side {
						t.Errorf("%s %s %s %s: %v", name, shape, compare, side, r)
					}
					_, r = plan.EvaluateV2(numberObject(t, in, true), numberObject(t, obs, false), seen, plan.ConformancePlanV2{}, elemid.ProfilePoC)
					if r == nil || r.Code != plan.CodeRequestInvalid || r.Side != side {
						t.Errorf("protocol 2: %s %s %s: %v", name, shape, side, r)
					}
				}
			}
		}
	}
}

// The identity text of floats, as the independent reference writes it (fixtures/numeric-identity).
func TestFloatIdentityCorpus(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/numeric-identity/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases [][2]string
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) < 1000 {
		t.Fatalf("%d cases, %v", len(doc.Cases), err)
	}
	set := collection.Collection{Topology: collection.TopologySet}
	for _, c := range doc.Cases {
		bits, err := strconv.ParseUint(c[0], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		if got := set.ElementKey(math.Float64frombits(bits)); got != c[1] {
			t.Errorf("%s: got %q, want %q", c[0], got, c[1])
		}
	}
}

// The library compares decimal values, a float as its shortest text, and holds a json.Number to the digit limit.
func TestTheLibraryComparesDecimalValues(t *testing.T) {
	long := json.Number(strings.Repeat("7", 4096))
	for name, c := range map[string]struct {
		intent, observed    interface{}
		matched, comparable bool
	}{
		"a float and its string":                    {0.1, "0.1", true, true},
		"a float32 and its float":                   {float32(0.5), "0.5", true, true},
		"a float32 is widened":                      {float32(0.1), "0.10000000149011612", true, true},
		"a float32 is not its text":                 {float32(0.1), "0.1", false, true},
		"an exponent at the limit":                  {"1e8192", "1e8192", true, true},
		"an exponent over the limit":                {"1e8193", "1e8193", false, false},
		"a zero over the limit":                     {"0e9999999", "0", false, false},
		"a literal zero, any exponent":              {json.Number("0e99999999"), 0, true, true},
		"over the limit in a fraction":              {"1e999999999/3", "1/3", false, false},
		"over the limit, below the library's own":   {"1e100000/3", "1e100000/3", false, false},
		"over the limit on the right of a fraction": {"1/3e100000", "1/3e100000", false, false},
		"two signs":                                  {"1e+-5", "1e+-5", false, false},
		"an octal-looking denominator":               {"12/014", "1", false, false},
		"an octal-looking numerator":                 {"010/3", "010/3", false, false},
		"a zero numerator":                           {"0/5", "0", true, true},
		"an underscore after a leading zero":         {"0_8/3", "8/3", false, false},
		"a valid octal numerator with an underscore": {"0_1/3", "1/3", false, false},
		"a signed octal-looking numerator":           {"-014/3", "-14/3", false, false},
		"a plain leading zero is decimal":            {"010", "10", true, true},
		"a plain leading zero, again":                {"014", "14", true, true},
		"hex text with an e, at the limit":           {"0x1e8192", "0x1e8192", true, true},
		"hex text with an e, over the limit":         {"0x1e8193", "0x1e8193", false, false},
		"not the binary value":                       {0.1, "0.1000000000000000055511151231257827021181583404541015625", false, true},
		"a large float is its text":                  {1e23, "100000000000000000000000", true, true},
		"a long literal as written":                  {json.Number("1.00000000000000001"), 1.0, false, true},
		"at the limit":                               {long, long, true, true},
		"over the limit, literal":                    {long + "7", long + "7", false, false},
		"over the limit, string":                     {string(long) + "7", string(long) + "7", false, false},
		"a non-finite float":                         {math.NaN(), 1.0, false, false},
	} {
		matched, comparable := conformance.Compare(c.intent, c.observed, conformance.CompareNumeric)
		if matched != c.matched || comparable != c.comparable {
			t.Errorf("%s: matched=%v comparable=%v", name, matched, comparable)
		}
	}
	for _, zeros := range []string{"1" + strings.Repeat("0", 4095), "1" + strings.Repeat("0", 4096)} {
		if over := canonical.OverDigitLimit(zeros); over != (len(zeros) > 4096) {
			t.Errorf("%d digits: over=%v", len(zeros), over)
		}
	}
	set := collection.Collection{Topology: collection.TopologySet}
	if set.ElementKey(long) == "" || set.ElementKey(long+"7") != "" {
		t.Error("the digit limit of an identity")
	}
	if _, why := collection.NumberFault(long); why != "" {
		t.Error(why)
	}
	if _, why := collection.NumberFault(long + "7"); why != "has more than 4096 digits" {
		t.Errorf("%q", why)
	}
}
