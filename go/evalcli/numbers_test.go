package evalcli

import (
	"bytes"
	"strings"
	"testing"
)

func answer(t *testing.T, request string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := Run(strings.NewReader(request), &out, Options{})
	return code, out.String()
}

func keyed(intent, observed string) string {
	return `{"protocol":1,"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"path":"v","compare":"exact"}]}]},` +
		`"intent":{"l":[{"k":` + intent + `,"v":"x"}]},"observed":{"l":[{"k":` + observed + `,"v":"x"}]},"observation":[{"path":"l","coverage":"observed"}]}`
}

// The refusal of a number names the side, the place and the reason; the intent comes first and members are read in order.
func TestARefusedNumberIsNamed(t *testing.T) {
	request := func(intent, observed string) string {
		return `{"protocol":1,"plan":{"scalars":[],"collections":[]},"intent":` + intent + `,"observed":` + observed + `,"observation":[]}`
	}
	for _, c := range []struct{ intent, observed, message string }{
		{`{}`, `{"a":{"b":[1,1e400]}}`, `the observed: /a/b/1 1e400 is not a finite number within the range of a 64-bit float`},
		{`{"z":1e-400,"a":9e-400}`, `{"a":1e400}`, `the intent: /a 9e-400 is not zero and reads as zero`},
	} {
		for i := 0; i < 20; i++ {
			code, out := answer(t, request(c.intent, c.observed))
			if code != ExitRejected || !strings.Contains(out, `"message":"`+c.message+`"`) {
				t.Fatalf("%d %s, want %q", code, out, c.message)
			}
		}
	}
}

// A key whose literal a float would round has no identity; one that only looks long, or is a short decimal, keeps it.
// Protocol 1 has a command in Go only; the Rust value tree cannot yet tell these apart.
func TestAKeyIsNeverRounded(t *testing.T) {
	for _, lossy := range []string{"1.00000000000000001", "0.1000000000000000000001", "9007199254740990.9", "1.5000000000000000000001e0", "123456789012345678.5"} {
		for _, request := range []string{keyed(lossy, lossy), keyed("1", lossy), keyed(lossy, "1")} {
			if code, out := answer(t, request); code != ExitRejected || !strings.Contains(out, "E_ELEMENT_IDENTITY") {
				t.Errorf("%s: %d %s", lossy, code, out)
			}
		}
	}
	for _, kept := range []string{"0.1", "0.10000000", "1.50", "15e-1", "1.0000000000000002", "1.0000000000000000000", "0.000e999999999", "5e-324", "-0.1"} {
		if code, out := answer(t, keyed(kept, kept)); code != ExitOK {
			t.Errorf("%s: %d %s", kept, code, out)
		}
	}
}
