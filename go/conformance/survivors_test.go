package conformance

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every native numeric kind is a number to Compare, compared by value and never against a non-number (r6 survivors: a kind could be
// dropped from the lists without a test failing).
func TestCompareReadsEveryNumericKind(t *testing.T) {
	kinds := []interface{}{int(1), int8(1), int16(1), int32(1), int64(1), uint(1), uint8(1), uint16(1), uint32(1), uint64(1), float32(1), float64(1), json.Number("1"), json.Number("1.0")}
	for _, ct := range []CompareType{CompareExact, CompareNumeric} {
		for i, a := range kinds {
			for j, b := range kinds {
				if m, c := Compare(a, b, ct); !m || !c {
					t.Errorf("%s: kinds %d and %d: matched %v comparable %v", ct, i, j, m, c)
				}
			}
			if m, c := Compare(a, "1", CompareExact); m || c {
				t.Errorf("exact: a number %T against a string: %v %v", a, m, c)
			}
			if m, c := Compare("1", a, CompareExact); m || c {
				t.Errorf("exact: a string against a number %T: %v %v", a, m, c)
			}
			if m, c := Compare(a, int64(2), ct); m || !c {
				t.Errorf("%s: %T 1 against 2: %v %v", ct, a, m, c)
			}
		}
	}
	// a number written outside any grammar is not comparable, on either side
	for _, bad := range []json.Number{"0x", "1_", "abc", "1e", ""} {
		if m, c := Compare(bad, int64(1), CompareExact); m || c {
			t.Errorf("exact: %q against 1: %v %v", bad, m, c)
		}
		if m, c := Compare(int64(1), bad, CompareExact); m || c {
			t.Errorf("exact: 1 against %q: %v %v", bad, m, c)
		}
	}
	// two numbers that cannot be read at all differ in nothing a comparison could name
	if m, c := Compare(json.Number("1e400"), json.Number("1e400"), CompareExact); c && !m {
		t.Errorf("exact: 1e400 against itself is comparable and not matched")
	}
	// the other kinds: equal by canonical bytes, and a different kind is not comparable
	if m, c := Compare(map[string]interface{}{"a": 1.0}, map[string]interface{}{"a": json.Number("1")}, CompareExact); !m || !c {
		t.Errorf("exact: equal maps: %v %v", m, c)
	}
	if m, c := Compare(true, "true", CompareExact); m || c {
		t.Errorf("exact: bool against string: %v %v", m, c)
	}
}

// A coverage or a compare type that is not one of the defined ones panics, for the caller to refuse (r6 survivors).
func TestAnUndefinedCoverageOrCompareTypePanics(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Errorf("%s did not panic", name)
				return
			}
			if s, ok := r.(string); !ok || !strings.HasPrefix(s, "conformance: invalid ") {
				t.Errorf("%s panicked with %v", name, r)
			}
		}()
		f()
	}
	mustPanic("ClassifyField", func() { ClassifyField(Coverage("x"), true, true) })
	mustPanic("ClassifyFieldValue", func() { ClassifyFieldValue(Coverage("x"), true, 1, 1, CompareExact) })
	mustPanic("Compare", func() { Compare(1, 1, CompareType("x")) })
}
