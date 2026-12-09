package canonical

import (
	"encoding/json"
	"strings"
	"testing"
)

// The writer renders every native integer kind by its digits, and the number-text guards sit exactly at their limits (r6 survivors).
func TestNativeIntegerKindsAndTextGuards(t *testing.T) {
	for _, c := range []struct {
		v    interface{}
		want string
	}{
		{int(-7), "-7"}, {int8(-8), "-8"}, {int16(-300), "-300"}, {int32(-70000), "-70000"}, {int64(-1 << 62), "-4611686018427387904"},
		{uint(7), "7"}, {uint8(255), "255"}, {uint16(65535), "65535"}, {uint32(4294967295), "4294967295"}, {uint64(18446744073709551615), "18446744073709551615"},
	} {
		got, err := ToCanonicalJSON(c.v)
		if err != nil || string(got) != c.want {
			t.Errorf("ToCanonicalJSON(%T %v) = %q, %v; want %q", c.v, c.v, got, err, c.want)
		}
	}
	for text, want := range map[string]bool{
		"0/5": false, "014/3": true, "1/0_1": true, "1/09": true, "08/3": true, "+014/3": true, "-09/3": true, "1/8": false, "0x1/3": false, "0o14/3": false,
		"5": false, "0a/3": false, "00/3": true, "0_1/3": true, "1/2/3": false,
	} {
		if got := AmbiguousFraction(text); got != want {
			t.Errorf("AmbiguousFraction(%q) = %v", text, got)
		}
	}
	for text, want := range map[string]bool{
		"e9999": true, "E9999": true, "1e9999": true, "1e8193": true, "1e8192": false, "1e+8193": true, "1e-8193": true, "1e0008193": true, "1e1_8193": true,
		"1": false, "1e": false, "1ex": false, "1p9000": true, "e": false, "e8192": false,
	} {
		if got := ExponentOverLimit(text); got != want {
			t.Errorf("ExponentOverLimit(%q) = %v", text, got)
		}
	}
	nines := func(n int) string { return strings.Repeat("9", n) }
	for text, want := range map[string]bool{
		nines(MaxNumberDigits): false, nines(MaxNumberDigits + 1): true, "0" + nines(MaxNumberDigits): true, "1" + strings.Repeat("0", MaxNumberDigits): true,
		"0x" + strings.Repeat("f", MaxNumberDigits-1): false, "0x" + strings.Repeat("f", MaxNumberDigits): true, strings.Repeat("f", MaxNumberDigits+1): false,
		"0X" + strings.Repeat("A", MaxNumberDigits+1): true,
	} {
		if got := OverDigitLimit(text); got != want {
			t.Errorf("OverDigitLimit(%d chars starting %q) = %v", len(text), text[:3], got)
		}
	}
}

// IsValue accepts exactly the representable kinds, each by itself (r6 survivors: a kind could be dropped from the list).
func TestIsValueAcceptsEveryRepresentableKind(t *testing.T) {
	for _, v := range []interface{}{nil, true, "s", int(1), int8(1), int16(1), int32(1), int64(1), uint(1), uint8(1), uint16(1), uint32(1), uint64(1), float32(1), float64(1),
		json.Number("1"), []interface{}{1, "a"}, map[string]interface{}{"a": nil}} {
		if !IsValue(v) {
			t.Errorf("IsValue(%T) is false", v)
		}
	}
	for _, v := range []interface{}{struct{}{}, []string{"a"}, map[string]string{}, complex(1, 1), make(chan int), []interface{}{struct{}{}}, map[string]interface{}{"a": uintptr(1)}} {
		if IsValue(v) {
			t.Errorf("IsValue(%T) is true", v)
		}
	}
}
