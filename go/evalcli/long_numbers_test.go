package evalcli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// A literal with a long integer part is read by its exact decimal value, not by strconv.ParseFloat (r6 S1: some releases read an
// integer part of more than 800 digits at the wrong place value). The answers are those of the contract: a literal outside the range
// of a float is E_REQUEST_INVALID, and `exact` compares the floats the literals read as.
func TestLongIntegerPartLiterals(t *testing.T) {
	long := func(zeros int, exp int) string { return "1" + strings.Repeat("0", zeros) + "e-" + itoa(exp) }
	for _, c := range []struct {
		name         string
		intent, seen string
		code, object string
	}{
		{"1e400 is out of the range of a float", long(1000, 600), long(1000, 600), "E_REQUEST_INVALID", ""},
		{"1e400 against 1e199", long(1000, 600), "1e199", "E_REQUEST_INVALID", ""},
		{"one, written with 800 zeros, equals 1", long(800, 800), "1", "", "CONFORMANT"},
		{"one, written with 800 zeros, is not 0.1", long(800, 800), "0.1", "", "DRIFT"},
		{"one, written with 4000 zeros, equals 1", long(4000, 4000), "1.0", "", "CONFORMANT"},
		{"1e300 written with 1000 zeros", long(1000, 700), "1e300", "", "CONFORMANT"},
		{"a zero with an exponent past int64", "0e9223372036854775808", "0", "", "CONFORMANT"},
		{"a negative zero with a long fraction and exponent", "-0.0e-99999999999999999999", "0", "", "CONFORMANT"},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := `{"protocol":1,"intent":{"a":` + c.intent + `},"observed":{"a":` + c.seen +
				`},"observation":[{"path":"a","coverage":"observed"}],"plan":{"scalars":[{"path":"a","compare":"exact"}],"collections":[]}}`
			var out bytes.Buffer
			exit := Run(bytes.NewReader([]byte(req)), &out, Options{})
			var r struct {
				Verdict *struct {
					Object string `json:"object"`
				} `json:"verdict"`
				Error *errorWire `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if c.code != "" {
				if exit != ExitRejected || r.Error == nil || r.Error.Code != c.code {
					t.Fatalf("exit %d %s", exit, out.String())
				}
				return
			}
			if exit != ExitOK || r.Verdict == nil || r.Verdict.Object != c.object {
				t.Fatalf("exit %d %s", exit, out.String())
			}
		})
	}
}

// itoa writes a non-negative number.
func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// A literal of zeros only is zero, whatever its exponent (r6 S7): compared as a number with itself and with 0, and as the key of an element,
// not "not comparable" and not a key without an identity.
func TestZeroWithAnExponentPastInt64(t *testing.T) {
	for _, zero := range []string{"0e9223372036854775808", "0.0e-99999999999999999999", "-0e99999999999999999999"} {
		scalar := `{"protocol":1,"intent":{"a":` + zero + `},"observed":{"a":0},"observation":[{"path":"a","coverage":"observed"}],` +
			`"plan":{"scalars":[{"path":"a","compare":"numeric"}],"collections":[]}}`
		key := `{"protocol":1,"intent":{"l":[{"k":` + zero + `,"v":1}]},"observed":{"l":[{"k":0,"v":1}]},` +
			`"observation":[{"path":"l","coverage":"observed"},{"path":"l/{k=0}/v","coverage":"observed"}],` +
			`"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"path":"v","compare":"exact"}]}]}}`
		for name, req := range map[string]string{"scalar": scalar, "key": key} {
			var out bytes.Buffer
			exit := Run(bytes.NewReader([]byte(req)), &out, Options{})
			var r struct {
				Verdict *struct {
					Object string `json:"object"`
				} `json:"verdict"`
			}
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if exit != ExitOK || r.Verdict == nil || r.Verdict.Object != "CONFORMANT" {
				t.Errorf("%s with %s: exit %d %s", name, zero, exit, out.String())
			}
		}
	}
}
