// Package canonical implements section A of docs/MATERIALIZATION-SPEC.md --
// one byte representation of a value tree, for digests and caches.
//
// This is the Go peer of this repo's own engine/src/canonical.rs, not a
// fresh re-derivation: both implement the identical, already-decided
// contract (section A), and both ultimately trace to the same source --
// CIC-Relay's pkg/canonicaljson/canonicaljson.go and
// core/nexus/iac/{number,digest}.go. Where the Rust side had to
// hand-port Go's behaviour (string escaping, float formatting, key
// sorting) because it had no access to Go's own standard library, this
// side simply reuses that standard library directly: encoding/json's
// string escaping and sort.Strings's byte-wise key order ARE section
// A4/A2, not separately-verified approximations of them.
//
// Unlike CIC-Relay's own split (a separate normalizeNumbers pass before
// canonicaljson.ToJSON), this writes a tree in one pass, mirroring
// canonical.rs's own to_canonical_json signature exactly -- an internal
// plumbing difference from the migration source, not a contract change.
//
// # What this does not cover yet
//
// The same two named, inherited gaps canonical.rs's own module doc
// names, neither fixed here either: Unicode normalization (A4) and
// TopologySet element canonical order (A6).
package canonical

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ToCanonicalJSON returns canonical JSON bytes for v (A1-A6): compact, no
// inter-token whitespace, object keys sorted by raw UTF-8 byte order,
// numbers per A3, strings escaped per A4, arrays kept in source order.
//
// Accepts the same value shapes encoding/json's own decoder produces:
// nil, bool, string, []interface{}, map[string]interface{}, any of Go's
// native integer/float kinds, and json.Number (this engine's equivalent
// of the Rust side's Value::BigInt, for integers wider than a machine
// word). A plain string is never treated as numeric, matching the Rust
// side's own Value::Str.
//
// Returns an error if any float leaf is NaN or infinite -- canonical
// JSON has no representation for either.
func ToCanonicalJSON(v interface{}) ([]byte, error) {
	var out bytes.Buffer
	if err := writeValue(&out, v, "$"); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Digest returns "sha256:" + lowercase-hex(SHA-256(b)) -- A7. No
// transform beyond the hash itself; b is expected to already be
// canonical (normally the output of ToCanonicalJSON).
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// IsValue reports whether v is a representable CIC value: nil, bool,
// string, any of Go's native integer/float kinds, json.Number, or a
// []interface{}/map[string]interface{} built recursively from the
// same set -- this package's own value domain, the Go peer of what
// the Rust side's Value enum can hold by construction (reader.rs).
//
// Review-caught on PR #32: unlike Rust, where an interface{}-typed
// argument has no equivalent (Value is a closed enum), Go's
// interface{} can hold ANY type -- a struct, a pointer, a []float64,
// a map[int]string -- none of which the Rust peer's closed value-tree
// can represent at all. A caller that accepts an interface{} value and
// treats its fmt.Sprintf("%v", ...) form as a stable identity or a
// canonical-byte input (go/collection's ElementKey; this package's own
// ToCanonicalJSON, which already rejects anything outside this domain
// via its own exhaustive type switch, independently of this function)
// must reject anything IsValue refuses first, not silently format or
// digest it -- the same "the type system can't close this off, so the
// boundary must" principle PR #31 already established for
// Coverage/CompareType, applied here to the value-tree shape itself,
// shared as one authority so collection/conformance need not each
// define their own copy of this domain.
//
// Deliberately does NOT reject NaN/Infinity -- shape and finiteness
// are orthogonal checks. Rust's own Value::Float can structurally hold
// a NaN too; it is ToCanonicalJSON's/canonical.rs's own finite check
// (and, in go/collection, its own non-finite pre-check) that rejects
// it, not the value type itself.
func IsValue(v interface{}) bool {
	switch vv := v.(type) {
	case nil, bool, string,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return true
	case []interface{}:
		for _, item := range vv {
			if !IsValue(item) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		for _, item := range vv {
			if !IsValue(item) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// writeValue appends the canonical bytes of v to out, recursing into
// slices and maps -- the Go peer of canonical.rs's own write_value. It
// rejects NaN/infinity and any Go type outside this package's value domain
// (see IsValue); path names the offending node in the error.
func writeValue(out *bytes.Buffer, v interface{}, path string) error {
	switch vv := v.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if vv {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case string:
		writeJSONString(out, vv)
	case []interface{}:
		return writeArray(out, vv, path)
	case map[string]interface{}:
		return writeMap(out, vv, path)

	// Exact-digit rendering, no precision loss -- Go's own FormatInt/
	// FormatUint already guarantee this, the same guarantee i64's own
	// Display gives the Rust side for its Value::Int case.
	case int:
		out.WriteString(strconv.FormatInt(int64(vv), 10))
	case int8:
		out.WriteString(strconv.FormatInt(int64(vv), 10))
	case int16:
		out.WriteString(strconv.FormatInt(int64(vv), 10))
	case int32:
		out.WriteString(strconv.FormatInt(int64(vv), 10))
	case int64:
		out.WriteString(strconv.FormatInt(vv, 10))
	case uint:
		out.WriteString(strconv.FormatUint(uint64(vv), 10))
	case uint8:
		out.WriteString(strconv.FormatUint(uint64(vv), 10))
	case uint16:
		out.WriteString(strconv.FormatUint(uint64(vv), 10))
	case uint32:
		out.WriteString(strconv.FormatUint(uint64(vv), 10))
	case uint64:
		out.WriteString(strconv.FormatUint(vv, 10))

	case float32:
		return writeFloat(out, float64(vv), path)
	case float64:
		return writeFloat(out, vv, path)

	// This engine's big-integer-precision leaf (the Value::BigInt
	// peer): a json.Number may hold more digits than any machine
	// integer, so it is tried as an integer digit run first, full
	// precision, never routed through float64. Only if that fails
	// (json.Number also holds decimal/exponent literals, e.g. from a
	// json.Decoder with UseNumber() on "4.5" or "1e2") does it fall
	// back to the float path a float64 leaf would take.
	case json.Number:
		if s, ok := CanonicalInteger(string(vv)); ok {
			out.WriteString(s)
			return nil
		}
		f, err := ReadFloat(string(vv))
		if err != nil {
			return fmt.Errorf("%s is %q, not a valid JSON number", path, string(vv))
		}
		return writeFloat(out, f, path)

	default:
		return fmt.Errorf("%s is a %T, not a representable canonical value", path, vv)
	}
	return nil
}

// writeFloat rejects NaN/infinity (canonical JSON has no representation
// for either) before writing CanonicalFloat's digits -- the Go peer of
// canonical.rs's own finite check on Value::Float.
func writeFloat(out *bytes.Buffer, f float64, path string) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf(
			"%s is %v, not a finite number; canonical JSON has no representation for NaN or infinity",
			path, f,
		)
	}
	out.WriteString(CanonicalFloat(f))
	return nil
}

// writeArray writes items as a JSON array in source order (A6: sequence
// order is significant, never sorted), each element's path suffixed with [i].
func writeArray(out *bytes.Buffer, items []interface{}, path string) error {
	out.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := writeValue(out, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
			return err
		}
	}
	out.WriteByte(']')
	return nil
}

// writeMap writes m as a JSON object with its keys sorted by raw UTF-8
// byte order (A2), each value's path suffixed with .key.
func writeMap(out *bytes.Buffer, m map[string]interface{}, path string) error {
	out.WriteByte('{')
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Raw UTF-8 byte order (A2) -- sort.Strings is already byte-wise
	// comparison on Go's UTF-8-encoded strings, no custom comparator
	// needed, matching Rust's str::Ord the Rust side relies on for the
	// identical reason.
	sort.Strings(keys)
	for i, k := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		writeJSONString(out, k)
		out.WriteByte(':')
		if err := writeValue(out, m[k], path+"."+k); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

// writeJSONString writes v as a JSON string token using encoding/json's
// own marshaler (A4) -- this IS section A4's escaping rule, not an
// approximation of it: the short escapes, the \uXXXX form for every
// other control character below U+0020, and the same \uXXXX form for
// '<', '>', '&', U+2028 and U+2029 (HTML-safe escaping, encoding/json's
// default, inherited rather than a deliberate design choice -- see
// canonical.rs's own doc comment for why changing it would silently
// change every existing digest). No Unicode normalization is applied.
func writeJSONString(out *bytes.Buffer, v string) {
	b, _ := json.Marshal(v) // string marshaling to JSON never errors
	out.Write(b)
}

// CanonicalFloat renders f in plain (non-exponent) decimal, shortest
// round-trip form, mapping negative zero to "0" -- A3, identical to
// CIC-Relay's own core/nexus/iac/number.go canonicalFloat and to this
// repo's Rust canonical_float (engine/src/canonical.rs), all three
// built on the same strconv.FormatFloat(f, 'f', -1, 64) guarantee.
func CanonicalFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

// MaxNumberDigits is the most digits a number may have, in any part of its text.
const MaxNumberDigits = 4096

// MaxExponent is the largest exponent a number text may write (in magnitude), in the numeric reading of a string.
const MaxExponent = 8192

// ExponentOverLimit reports whether a string, read as a number, writes an exponent over MaxExponent: the text after its last
// 'e', 'E', 'p' or 'P' is an optional sign and digits only, and their value is too large. (The numerator and the denominator of
// a fraction `a/b` take no exponent, so a fraction is never over the limit.) Asked before the text is converted, so that no
// power of ten or two of that size is ever computed.
func ExponentOverLimit(text string) bool {
	at := strings.LastIndexAny(text, "eEpP")
	if at < 0 {
		return false
	}
	rest := text[at+1:]
	if rest != "" && (rest[0] == '+' || rest[0] == '-') {
		rest = rest[1:]
	}
	// a separator inside the exponent is read past, as the parsers do (`1e1_8193` is 10^18193)
	rest = strings.ReplaceAll(rest, "_", "")
	if rest == "" || strings.Trim(rest, "0123456789") != "" {
		return false
	}
	rest = strings.TrimLeft(rest, "0")
	return len(rest) > 4 || (len(rest) == 4 && rest > "8192")
}

// AmbiguousFraction reports whether a string is a fraction `a/b` with a side that has a leading zero followed by a digit or an
// underscore (`014`): Go reads such a side as octal, another reader as decimal, so the text names no number. `0/5`, `0x1/3` and
// `0o14/3` are not ambiguous.
func AmbiguousFraction(text string) bool {
	if !strings.Contains(text, "/") {
		return false
	}
	for _, side := range strings.Split(text, "/") {
		side = strings.TrimLeft(side, "+-")
		if len(side) >= 2 && side[0] == '0' && (side[1] == '_' || (side[1] >= '0' && side[1] <= '9')) {
			return true
		}
	}
	return false
}

// jsonNumberText is the grammar of a JSON number.
var jsonNumberText = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// IsJSONNumber reports whether a text is written in the grammar of a JSON number.
func IsJSONNumber(text string) bool { return jsonNumberText.MatchString(text) }

// ZeroNumber reports whether a text in the grammar of a JSON number has a mantissa of zeros only, whatever its exponent: it is
// zero, and an exponent of any size is not converted (`0e9223372036854775808`, `0.0e-99999999999999999999`).
func ZeroNumber(text string) bool {
	if !jsonNumberText.MatchString(text) {
		return false
	}
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		text = text[:i]
	}
	return !strings.ContainsAny(text, "123456789")
}

// maxReadExponent is the exponent, in magnitude, past which a non-zero literal of at most MaxNumberDigits digits is outside the
// range of a 64-bit float at once: its decimal value is at least 10^(exponent-MaxNumberDigits) or at most 10^(MaxNumberDigits+exponent),
// and a float reaches only 10^308 and 10^-324. 20000 is far past both, so no literal in range is cut here.
const maxReadExponent = 20000

// ReadFloat reads a number text as the nearest 64-bit float, the same on every toolchain. A text in the grammar of a JSON number
// is converted from its exact decimal value (math/big), never through strconv.ParseFloat, whose slow path gives a wrong value for an
// integer part of more than 800 digits in some releases (Go 1.25 and 1.26, fixed in 1.27); any other text (a hexadecimal one a
// library caller put in a json.Number) is read by strconv.ParseFloat, as before. The answer is that of strconv.ParseFloat where that
// is right: an overflow is +-Inf and an error, an underflow is a zero and no error (the caller asks the mantissa).
func ReadFloat(text string) (float64, error) {
	if !jsonNumberText.MatchString(text) {
		return strconv.ParseFloat(text, 64)
	}
	negative := strings.HasPrefix(text, "-")
	if ZeroNumber(text) {
		if negative {
			return math.Copysign(0, -1), nil
		}
		return 0, nil
	}
	// the exponent is read as text: it is not converted when it is far outside any float
	exp := 0
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		digits := strings.TrimLeft(strings.TrimLeft(text[i+1:], "+-"), "0")
		if len(digits) > 7 {
			exp = maxReadExponent + 1
		} else if digits != "" {
			exp, _ = strconv.Atoi(digits)
		}
		if text[i+1] == '-' {
			exp = -exp
		}
	}
	if exp > maxReadExponent {
		return math.Inf(boolSign(negative)), strconv.ErrRange
	}
	if exp < -maxReadExponent {
		return math.Copysign(0, float64(boolSign(negative))), nil
	}
	r, ok := new(big.Rat).SetString(text)
	if !ok {
		return strconv.ParseFloat(text, 64)
	}
	f, _ := r.Float64()
	if math.IsInf(f, 0) {
		return f, strconv.ErrRange
	}
	return f, nil
}

// DecimalRat reads the exact decimal value of a number text. A literal of zeros only is zero whatever its exponent (it is not
// converted: big.Rat.SetString refuses an exponent past int64, which the contract does not); any other text goes to
// big.Rat.SetString as it is.
func DecimalRat(text string) (*big.Rat, bool) {
	if ZeroNumber(text) {
		return new(big.Rat), true
	}
	return new(big.Rat).SetString(text)
}

// boolSign is -1 for a negative number and 1 for the other.
func boolSign(negative bool) int {
	if negative {
		return -1
	}
	return 1
}

// OverDigitLimit reports whether a number text has more digits than MaxNumberDigits; asked before the text is converted.
func OverDigitLimit(text string) bool {
	// a text with a hexadecimal prefix counts a-f as digits too
	hex := strings.ContainsAny(text, "xX")
	n := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if (c >= '0' && c <= '9') || (hex && ((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'))) {
			n++
		}
	}
	return n > MaxNumberDigits
}

// CanonicalInteger normalizes a signed decimal digit run -- A3's
// big.Int-equivalent case, this repo's Rust canonical_integer's peer:
// sign folded, leading zeros stripped, "-0"/"+0" -> "0". Returns
// ok=false if s is not actually a plain signed digit run (unlike the
// Rust side, which can assume this precondition from Value::BigInt's
// own invariant, this package has no such type to lean on -- json.Number
// is not guaranteed to hold only digits, since encoding/json also uses
// it for decimal/exponent literals -- so this function checks rather
// than assumes).
func CanonicalInteger(s string) (string, bool) {
	i, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return "", false
	}
	return i.String(), true
}
