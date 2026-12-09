package evalcli

import (
	"encoding/json"
	"strings"
	"testing"
)

// A comparison that did not happen shows no conformance: neither an empty plan nor a list whose elements are compared in
// no field yields CONFORMANT, under either protocol.
func TestNothingComparedIsNeverConformant(t *testing.T) {
	const v2 = `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1",`
	keyed := `"keys":[{"name":"k","type":"string"}],"elements":[]`
	for name, c := range map[string]struct {
		request, object, code string
	}{
		"protocol 2, an empty plan":                     {v2 + `"intent":{"n":"a"},"observed":{"n":"b"},"observation":[],"plan":{"scalars":[],"collections":[]}}`, "INCOMPLETE", ""},
		"protocol 2, both lists empty and nothing else": {v2 + `"intent":{"l":[]},"observed":{"l":[]},"observation":[],"plan":{"scalars":[],"collections":[{"path":"$.l","keys":[{"name":"k","type":"string"}],"elements":[{"path":"$.k","compare":"exact"}]}]}}`, "INCOMPLETE", ""},
		"protocol 2, a list compared in no field":       {v2 + `"intent":{"n":"a","l":[{"k":"x"}]},"observed":{"n":"a","l":[{"k":"y"}]},"observation":[{"path":"$.n","coverage":"observed"}],"plan":{"scalars":[{"path":"$.n","compare":"exact"}],"collections":[{"path":"$.l",` + keyed + `}]}}`, "", CodePlanInvalid},
		"protocol 1, an empty plan":                     {`{"protocol":1,"intent":{"n":"a"},"observed":{"n":"b"},"observation":[],"plan":{"scalars":[],"collections":[]}}`, "INCOMPLETE", ""},
		"protocol 1, a list compared in no field":       {`{"protocol":1,"intent":{"l":[{"k":"x"}]},"observed":{"l":[{"k":"y"}]},"observation":[],"plan":{"scalars":[],"collections":[{"path":"/l","topology":"map","keys":["k"],"elements":[]}]}}`, "", CodePlanInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			exit := Run(strings.NewReader(c.request), &out, Options{})
			var r struct {
				Verdict *struct {
					Object string `json:"object"`
				} `json:"verdict"`
				Error *errorWire `json:"error"`
			}
			if err := json.Unmarshal([]byte(out.String()), &r); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
			if c.code != "" {
				if r.Error == nil || r.Error.Code != c.code || r.Verdict != nil || exit != ExitRejected {
					t.Fatalf("exit %d: %s", exit, out.String())
				}
				return
			}
			if r.Verdict == nil || r.Verdict.Object != c.object || exit != 0 {
				t.Fatalf("exit %d: %s", exit, out.String())
			}
		})
	}
}
