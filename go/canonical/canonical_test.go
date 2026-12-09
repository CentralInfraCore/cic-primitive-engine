package canonical

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := ToCanonicalJSON(v)
	if err != nil {
		t.Fatalf("ToCanonicalJSON(%#v): %v", v, err)
	}
	return string(b)
}

// Mirrors engine/src/canonical.rs's data_types_mirror_go, which itself
// mirrors TestToJSON_DataTypes in pkg/canonicaljson/canonicaljson_test.go.
func TestDataTypesMirrorRust(t *testing.T) {
	cases := []struct {
		name string
		v    interface{}
		want string
	}{
		{"null", nil, "null"},
		{"true", true, "true"},
		{"false", false, "false"},
		{"float", 123.456, "123.456"},
		{"zero float", 0.0, "0"},
		{"string", "hello world", "\"hello world\""},
		{"empty array", []interface{}{}, "[]"},
		{
			"mixed array",
			[]interface{}{1.0, "two", true, nil},
			"[1,\"two\",true,null]",
		},
		{"empty map", map[string]interface{}{}, "{}"},
		{
			"sorted map",
			map[string]interface{}{"c": 3.0, "a": 1.0, "b": 2.0},
			"{\"a\":1,\"b\":2,\"c\":3}",
		},
		{"int", 42, "42"},
	}
	for _, c := range cases {
		if got := mustJSON(t, c.v); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Mirrors canonical.rs's nested_structure_mirrors_go.
func TestNestedStructureMirrorsRust(t *testing.T) {
	nested := map[string]interface{}{
		"zulu": "last",
		"alpha": []interface{}{
			"one",
			map[string]interface{}{"gamma": true, "beta": false},
		},
		"x-ray": 123,
	}
	want := `{"alpha":["one",{"beta":false,"gamma":true}],"x-ray":123,"zulu":"last"}`
	if got := mustJSON(t, nested); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Mirrors canonical.rs's numbers_mirror_cic_canonical.
func TestNumbersMirrorRust(t *testing.T) {
	cases := []struct {
		v    interface{}
		want string
	}{
		{4.0, "4"},
		{4.5, "4.5"},
		{-0.0, "0"},
		{1000.0, "1000"},
		{-7, "-7"},
		{0, "0"},
		// Beyond f64's 53-bit mantissa: int64 keeps full precision, no
		// float64 round-trip -- the same boundary engine/src/canonical.rs
		// pins with Value::Int(i64).
		{int64(9_007_199_254_740_993), "9007199254740993"},
		{int64(9_007_199_254_740_992), "9007199254740992"},
	}
	for _, c := range cases {
		if got := mustJSON(t, c.v); got != c.want {
			t.Errorf("%v: got %q, want %q", c.v, got, c.want)
		}
	}
}

// Mirrors canonical.rs's extreme_magnitude_floats_match_go_format_float_exactly.
func TestExtremeMagnitudeFloats(t *testing.T) {
	cases := []struct {
		v    float64
		want string
	}{
		{1e20, "100000000000000000000"},
		{1e21, "1000000000000000000000"},
		{1e30, "1000000000000000000000000000000"},
		{1e-10, "0.0000000001"},
		{1e-100, "0.0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001"},
		{5e-324, "0.000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000005"},
	}
	for _, c := range cases {
		if got := mustJSON(t, c.v); got != c.want {
			t.Errorf("%v: got %q, want %q", c.v, got, c.want)
		}
	}
}

// Mirrors canonical.rs's non_finite_floats_are_rejected_not_written.
func TestNonFiniteFloatsAreRejected(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := ToCanonicalJSON(v); err == nil {
			t.Errorf("%v: expected rejection, got none", v)
		}
	}
	// The rejection carries the path to the offending value, not just
	// "somewhere in the tree".
	nested := map[string]interface{}{"a": []interface{}{1, math.NaN()}}
	_, err := ToCanonicalJSON(nested)
	if err == nil {
		t.Fatal("expected rejection for nested NaN")
	}
	if want := "$.a[1]"; !contains(err.Error(), want) {
		t.Errorf("error %q does not name path %q", err.Error(), want)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && indexOf(s, substr) >= 0
}

func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}

// Mirrors canonical.rs's string_escaping_matches_go_json_marshal.
func TestStringEscaping(t *testing.T) {
	escLt := fmt.Sprintf("\\u%04x", '<')
	escGt := fmt.Sprintf("\\u%04x", '>')
	escAmp := fmt.Sprintf("\\u%04x", '&')
	want := "\"a" + escLt + "b" + escGt + "c" + escAmp + "d\""
	if got := mustJSON(t, "a<b>c&d"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	lineSep := string(rune(0x2028))
	paraSep := string(rune(0x2029))
	escLine := fmt.Sprintf("\\u%04x", 0x2028)
	escPara := fmt.Sprintf("\\u%04x", 0x2029)
	want2 := "\"line" + escLine + "sep" + escPara + "para\""
	if got := mustJSON(t, "line"+lineSep+"sep"+paraSep+"para"); got != want2 {
		t.Errorf("got %q, want %q", got, want2)
	}
	// Precomposed "café" (U+00E9) -- different UTF-8 bytes from the
	// decomposed form below, by design (A4's named Unicode-normalization
	// gap): both are legal, neither is canonicalized toward the other.
	b, err := ToCanonicalJSON("café")
	if err != nil {
		t.Fatal(err)
	}
	if want := "\"caf\xc3\xa9\""; string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
	b, err = ToCanonicalJSON("café")
	if err != nil {
		t.Fatal(err)
	}
	if want := "\"cafe\xcc\x81\""; string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
}

// Mirrors canonical.rs's control_character_escaping_matches_go_json_marshal.
func TestControlCharacterEscaping(t *testing.T) {
	cases := []struct {
		ch      rune
		escaped string
	}{
		{0x00, `\u0000`},
		{0x07, `\u0007`},
		{0x08, `\b`},
		{0x09, `\t`},
		{0x0A, `\n`},
		{0x0B, `\u000b`},
		{0x0C, `\f`},
		{0x0D, `\r`},
		{0x0E, `\u000e`},
		{0x1F, `\u001f`},
	}
	for _, c := range cases {
		want := "\"" + c.escaped + "\""
		if got := mustJSON(t, string(c.ch)); got != want {
			t.Errorf("char %U: got %q, want %q", c.ch, got, want)
		}
	}
	// DEL (0x7F) is NOT escaped by encoding/json.Marshal, and must not
	// be escaped here either.
	b, err := ToCanonicalJSON(string(rune(0x7F)))
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{'"', 0x7F, '"'}; string(b) != string(want) {
		t.Errorf("got %v, want %v", b, want)
	}
}

func TestDigestIsSHA256WithLowercaseHexPrefix(t *testing.T) {
	d := Digest([]byte("{}"))
	if len(d) != len("sha256:")+64 {
		t.Fatalf("unexpected digest length: %q", d)
	}
	if d[:len("sha256:")] != "sha256:" {
		t.Fatalf("missing sha256: prefix: %q", d)
	}
	if Digest([]byte("{}")) != d {
		t.Error("digest is not deterministic")
	}
	if Digest([]byte("[]")) == d {
		t.Error("digest is not sensitive to its input")
	}
}

// Mirrors canonical.rs's big_integers_normalize_like_go_big_int, using
// json.Number as the engine's Value::BigInt peer.
func TestBigIntegersNormalize(t *testing.T) {
	cases := []struct {
		literal string
		want    string
	}{
		{"9223372036854775808", "9223372036854775808"},
		{"9223372036854775809", "9223372036854775809"},
		{"-9223372036854775809", "-9223372036854775809"},
		{"000000123", "123"},
		{"-00000123", "-123"},
		{"0", "0"},
		{"-0", "0"},
		{"+0", "0"},
		{"+123", "123"},
		{
			"1234567890123456789012345678901234567890",
			"1234567890123456789012345678901234567890",
		},
		{
			"-1234567890123456789012345678901234567890",
			"-1234567890123456789012345678901234567890",
		},
	}
	for _, c := range cases {
		if got := mustJSON(t, json.Number(c.literal)); got != c.want {
			t.Errorf("literal %q: got %q, want %q", c.literal, got, c.want)
		}
	}
}

type testStruct struct{ X int }

// IsValue was added on PR #32, for go/collection's ElementKey to
// validate its input against -- see that package for the bug this
// closed. Verified directly here too: every shape this package's own
// ToCanonicalJSON accepts must be IsValue, and the shapes a Go
// interface{} can hold that have no Rust Value equivalent (a struct, a
// pointer, a non-string-keyed map, a non-interface{}-element slice)
// must not be.
func TestIsValueAcceptsExactlyTheSupportedShapes(t *testing.T) {
	valid := []interface{}{
		nil, true, "s", 1, int64(1), float64(1.5), json.Number("1"),
		[]interface{}{}, []interface{}{1, "s", nil},
		map[string]interface{}{}, map[string]interface{}{"a": 1},
		// Nested, including a non-finite leaf -- IsValue is a shape
		// check only; finiteness is a separate, orthogonal concern
		// (see this function's own doc comment).
		[]interface{}{math.NaN()},
		map[string]interface{}{"nested": []interface{}{1, 2}},
	}
	for _, v := range valid {
		if !IsValue(v) {
			t.Errorf("IsValue(%#v) = false, want true", v)
		}
	}

	invalid := []interface{}{
		testStruct{1},
		&testStruct{1},
		[]float64{1, 2},
		map[int]string{1: "x"},
		[]interface{}{testStruct{1}},                 // invalid nested in a valid slice
		map[string]interface{}{"a": testStruct{1}},   // invalid nested in a valid map
		map[string]interface{}{"a": []float64{1, 2}}, // wrong slice element type, nested
	}
	for _, v := range invalid {
		if IsValue(v) {
			t.Errorf("IsValue(%#v) = true, want false", v)
		}
	}
}

// The Go peer of the Rust canonicalizer's R-CANON-BIGINT-DIGITS (#52): Go has
// no BigInt type to lean on, so a malformed json.Number must come back as an
// error from the writer itself, never a panic and never a garbage token.
func TestMalformedNumberIsAnErrorNotAPanic(t *testing.T) {
	for _, s := range []string{"", "+", "-", "nope", "12 3", "0x10", "--1"} {
		if b, err := ToCanonicalJSON(json.Number(s)); err == nil {
			t.Errorf("json.Number(%q) canonicalized to %q, want an error", s, b)
		}
	}
	// Nested, the error still surfaces instead of a half-written object.
	if _, err := ToCanonicalJSON(map[string]interface{}{"a": []interface{}{json.Number("nope")}}); err == nil {
		t.Error("nested malformed json.Number was accepted")
	}
}

// #57: where a double lies exactly halfway between two equally short decimals,
// Go's strconv rounds half to even on the shortest digit string, and the Rust
// engine must agree byte for byte (see canonical.rs, shortest_digits). These
// pin the reference side so a change in the Go toolchain's behaviour is noticed
// instead of silently turning the Rust port into the odd one out.
func TestFloatExactDecimalTiesRoundHalfEven(t *testing.T) {
	for _, c := range []struct {
		bits uint64
		want string
	}{
		{0x4309f2b93fedf812, "912968984149762.2"},
		{0x4304c4b2d5e7d492, "730721488272018.2"},
		{0x42dca9f87aac35a8, "126065375359190.62"},
		{0x430a60dff0e37f42, "928108041236456.2"},
	} {
		f := math.Float64frombits(c.bits)
		if got := CanonicalFloat(f); got != c.want {
			t.Errorf("%#x: CanonicalFloat = %s, want %s", c.bits, got, c.want)
		}
		if got := CanonicalFloat(-f); got != "-"+c.want {
			t.Errorf("-%#x: CanonicalFloat = %s, want -%s", c.bits, got, c.want)
		}
	}
	// The literal that exposed it: three spellings, one double.
	for _, lit := range []string{"912968984149762.2", "912968984149762.25", "912968984149762.3"} {
		got, err := ToCanonicalJSON(json.Number(lit))
		if err != nil || string(got) != "912968984149762.2" {
			t.Errorf("%s -> %s, %v", lit, got, err)
		}
	}
}

// TestLimitPredicatesAtTheirEdges pins the digit and exponent limit predicates at their edges. The review of 077236d left three
// mutants of the Rust twins alive (nothing pinned the 4096-digit edge of a text that writes an exponent, nor a hexadecimal text
// whose last `e` is followed by more than four non-digit characters); the Rust tests of the same name pin the same expectations.
func TestLimitPredicatesAtTheirEdges(t *testing.T) {
	rep := strings.Repeat
	digit := []struct {
		text string
		over bool
	}{
		{rep("1", 4094) + "e5", false},
		{rep("1", 4096) + "e", false},
		{rep("1", 4095) + "E5", false},
		{rep("1", 4095) + "e5", false},
		{rep("1", 4096) + "e5", true},
		{rep("1", 4097), true},
		{"0x" + rep("f", 4095), false},
		{"0x" + rep("f", 4096), true},
		{"0X" + rep("F", 4095), false},
		{"0X" + rep("F", 4096), true},
		// the lowest letters of both cases are digits too
		{"0x" + rep("a", 4095), false},
		{"0x" + rep("a", 4096), true},
		{"0X" + rep("A", 4095), false},
		{"0X" + rep("A", 4096), true},
	}
	for _, c := range digit {
		if got := OverDigitLimit(c.text); got != c.over {
			t.Errorf("OverDigitLimit(%.12s... len %d) = %v, want %v", c.text, len(c.text), got, c.over)
		}
	}
	exp := []struct {
		text string
		over bool
	}{
		{"0x1ebcdfab", false},
		{"0x1ebcdfab12345", false},
		{"1e8192", false},
		{"1e8193", true},
		{"1e99999", true},
		{"1e1_8193", true},
		// every separator is read past, not only the first
		{"1e1_0_0_0_0_0_0", true},
		{"1e-1_0_0_0_0_0_0", true},
		{"1e8_1_9_2", false},
		{"1e8_1_9_3", true},
		{"1e", false},
		{"1e-", false},
		{"1e99999x", false},
	}
	for _, c := range exp {
		if got := ExponentOverLimit(c.text); got != c.over {
			t.Errorf("ExponentOverLimit(%q) = %v, want %v", c.text, got, c.over)
		}
	}
}

// ReadFloat answers what strconv.ParseFloat answers where that is right (a text of at most 800 digits in the integer part), on any
// text in the grammar of a JSON number, so that the reading does not depend on the toolchain's ParseFloat.
func TestReadFloatAgreesWithParseFloatWhereThatIsRight(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	digits := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('0' + rnd.Intn(10))
		}
		return string(b)
	}
	for i := 0; i < 20000; i++ {
		text := ""
		if rnd.Intn(3) == 0 {
			text = "-"
		}
		text += string(rune('1'+rnd.Intn(9))) + digits(rnd.Intn(30)+rnd.Intn(2)*rnd.Intn(300))
		if rnd.Intn(2) == 0 {
			text += "." + digits(1+rnd.Intn(25))
		}
		if rnd.Intn(2) == 0 {
			text += []string{"e", "E"}[rnd.Intn(2)] + []string{"", "+", "-"}[rnd.Intn(3)] + digits(1+rnd.Intn(3))
		}
		if !IsJSONNumber(text) {
			t.Fatalf("the generator wrote %q", text)
		}
		want, werr := strconv.ParseFloat(text, 64)
		got, gerr := ReadFloat(text)
		if math.Float64bits(got) != math.Float64bits(want) || (gerr == nil) != (werr == nil) {
			t.Fatalf("ReadFloat(%q) = %v, %v; ParseFloat = %v, %v", text, got, gerr, want, werr)
		}
	}
}

// The values strconv.ParseFloat of Go 1.25 and 1.26 gets wrong for an integer part of more than 800 digits (the r6 review, S1): the
// reading is the exact decimal value, whatever the toolchain.
func TestReadFloatOfALongIntegerPart(t *testing.T) {
	rep := strings.Repeat
	for _, c := range []struct {
		text string
		want float64
		over bool
	}{
		{"1" + rep("0", 1000) + "e-600", math.Inf(1), true}, // 1e400
		{"1" + rep("0", 800) + "e-800", 1, false},
		{"1" + rep("0", 4000) + "e-4000", 1, false},
		{"1" + rep("0", 1000) + "e-1000", 1, false},
		{"1" + rep("0", 1000) + "e-700", 1e300, false},
		{"-1" + rep("0", 1000) + "e-600", math.Inf(-1), true},
	} {
		got, err := ReadFloat(c.text)
		if got != c.want || (err != nil) != c.over {
			t.Errorf("ReadFloat(%.12s... len %d) = %v, %v; want %v, over %v", c.text, len(c.text), got, err, c.want, c.over)
		}
	}
}

// The edges of the range of a float and the exponents of a zero.
func TestReadFloatAtTheEdgesOfTheRange(t *testing.T) {
	for _, c := range []struct {
		text string
		want float64
		over bool
	}{
		{"1.7976931348623157e308", math.MaxFloat64, false},
		{"1.7976931348623158e308", math.MaxFloat64, false}, // within half an ulp of the largest float
		{"1.797693134862315808e308", math.Inf(1), true},    // half an ulp above it, and more
		{"1e309", math.Inf(1), true},
		{"5e-324", 5e-324, false},
		{"2.5e-324", 5e-324, false}, // more than half of the smallest float rounds up to it
		{"2.4e-324", 0, false},      // less than half rounds down: an underflow, a zero, the caller asks the mantissa
		{"2e-324", 0, false},
		{"1e-400", 0, false},
		{"1e99999999999999999999", math.Inf(1), true},
		{"-1e99999999999999999999", math.Inf(-1), true},
		{"1e-99999999999999999999", 0, false},
		{"0e9223372036854775808", 0, false},
		{"0.0e-99999999999999999999", 0, false},
		{"-0e5", math.Copysign(0, -1), false},
	} {
		got, err := ReadFloat(c.text)
		if math.Float64bits(got) != math.Float64bits(c.want) || (err != nil) != c.over {
			t.Errorf("ReadFloat(%q) = %v, %v; want %v, over %v", c.text, got, err, c.want, c.over)
		}
	}
	for _, text := range []string{"0", "-0", "0.000", "0e0", "0E-5", "0.0e+99999999999999999999"} {
		if !ZeroNumber(text) {
			t.Errorf("%q is a zero", text)
		}
		if r, ok := DecimalRat(text); !ok || r.Sign() != 0 {
			t.Errorf("DecimalRat(%q) = %v, %v", text, r, ok)
		}
	}
	for _, text := range []string{"1", "0.1", "1e0", "0x0", "0xap1", "", "e5", "00", "0e", ".0", "-"} {
		if ZeroNumber(text) {
			t.Errorf("%q is no zero number", text)
		}
	}
}
