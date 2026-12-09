package collection

import (
	"encoding/json"
	"math"
	"testing"
)

// Library-level numbers (r6 survivors that the command never reaches with a native Go number): what a float32 or float64 or a
// json.Number written outside the JSON grammar means as an identity, and what NumberFault names.
func TestIdentityOfNativeAndOddNumbers(t *testing.T) {
	for _, c := range []struct {
		v       interface{}
		display string
		ok      bool
		why     string
	}{
		{float32(2), "2", true, ""},
		{float32(2.5), "2.5", true, ""},
		{float32(1e10), "10000000000", true, ""},
		{float64(-3), "-3", true, ""},
		{math.Copysign(0, -1), "0", true, ""},
		{float64(1 << 60), "", false, ""}, // a whole float past 2^53 - 1 names no integer
		{float64(1<<53 + 2), "", false, ""},
		{float64(1<<53 - 1), "9007199254740991", true, ""},
		{float64(2.5), "2.5", true, ""},
		{math.Inf(1), "", false, "is not a finite number"},
		{math.NaN(), "", false, "is not a finite number"},
		{float32(math.Inf(1)), "", false, "is not a finite number"},
		{json.Number("0x1"), "", false, "0x1 is not a decimal number"},
		{json.Number("1_0"), "", false, "1_0 is not a decimal number"},
		{json.Number("1e400"), "", false, "1e400 is not a finite number within the range of a 64-bit float"},
		{json.Number("1e-400"), "", false, "1e-400 is not zero and reads as zero"},
		{json.Number("1.5e"), "", false, "1.5e is not a decimal number"},
		{json.Number("1.00000000000000001"), "", false, ""}, // rounds when read: no identity, no fault of its own
		{json.Number("0.10"), "0.1", true, ""},
		{json.Number("-0"), "0", true, ""},
	} {
		d, ok := GoDisplay(c.v)
		if d != c.display || ok != c.ok {
			t.Errorf("GoDisplay(%T %v) = %q, %v; want %q, %v", c.v, c.v, d, ok, c.display, c.ok)
		}
		if _, why := NumberFault(c.v); why != c.why {
			t.Errorf("NumberFault(%T %v): %q; want %q", c.v, c.v, why, c.why)
		}
	}
	// a fault is found at the place the number is, in key order
	at, why := NumberFault(map[string]interface{}{"b": []interface{}{1.0, math.Inf(1)}, "a": json.Number("0x1")})
	if at != "/a" || why == "" {
		t.Errorf("NumberFault in a map: %q %q", at, why)
	}
	at, _ = NumberFault([]interface{}{1.0, map[string]interface{}{"x": math.NaN()}})
	if at != "/1/x" {
		t.Errorf("NumberFault in a list: %q", at)
	}
	for _, v := range []interface{}{float32(math.Inf(1)), []interface{}{1.0, math.NaN()}, map[string]interface{}{"a": math.Inf(-1)}} {
		if !containsNonFinite(v) {
			t.Errorf("containsNonFinite(%v) is false", v)
		}
	}
	if containsNonFinite(float64(1)) || containsNonFinite(float32(1)) {
		t.Error("a finite number is not non-finite")
	}
	// an integer-valued float beyond the exact range has no identity inside a list or map either
	if _, ok := GoDisplay([]interface{}{float64(1 << 60)}); ok {
		t.Error("a list holding 2^60 as a float has an identity")
	}
	if d, ok := GoDisplay(map[string]interface{}{"a": float32(1)}); !ok || d != "map[a:1]" {
		t.Errorf("a map holding a float32: %q %v", d, ok)
	}
}

// The helpers behind the identity of a number, at their edges (r6 survivors).
func TestNumberHelpersAtTheirEdges(t *testing.T) {
	if at, why := NumberFault(map[string]interface{}{"a": 1.0, "b": math.NaN()}); at != "/b" || why == "" {
		t.Errorf("a fault after a clean member: %q %q", at, why)
	}
	// a map with a non-finite member has no identity, whatever its other members are
	for _, e := range []interface{}{map[string]interface{}{"k": math.NaN()}, map[string]interface{}{"k": 1, "j": math.Inf(1)}} {
		for _, topo := range []CollectionTopology{TopologyMap} {
			if got := (Collection{Topology: topo, Keys: []string{"k", "j"}}).ElementKey(e); got != "" {
				t.Errorf("ElementKey(%v) = %q; want no identity", e, got)
			}
		}
	}
	if got := (Collection{Topology: TopologySet}).ElementKey(math.Inf(1)); got != "" {
		t.Errorf("a set element that is infinite has an identity: %q", got)
	}
	if literalFault("Inf") != "is not a finite number within the range of a 64-bit float" {
		t.Errorf("literalFault(Inf) = %q", literalFault("Inf"))
	}
	if nonZeroSignificand("e5") || !nonZeroSignificand("1e5") || nonZeroSignificand("0.0e5") || !nonZeroSignificand("0.01") {
		t.Error("nonZeroSignificand reads the digits before the exponent only")
	}
	if !rounded("abc", 1) || rounded("1.50", 1.5) || !rounded("1.00000000000000001", 1) {
		t.Error("rounded")
	}
}
