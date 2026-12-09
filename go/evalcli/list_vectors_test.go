package evalcli

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The hand-written outcomes of fixtures/lists/vectors.json on the real command path, protocol 1 and 2.
func TestListVectors(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/lists/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name    string `json:"name"`
			Request string `json:"request"`
			Expect  struct {
				Object string            `json:"object"`
				Fields map[string]string `json:"fields"`
				Code   string            `json:"code"`
				Side   string            `json:"side"`
			} `json:"expect"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 40 {
		t.Fatalf("only %d cases", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var out bytes.Buffer
			exit := Run(bytes.NewReader([]byte(c.Request)), &out, Options{})
			var r struct {
				Verdict *struct {
					Object string            `json:"object"`
					Fields map[string]string `json:"fields"`
				} `json:"verdict"`
				Error *errorWire `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
			if c.Expect.Code != "" {
				if exit != ExitRejected || r.Verdict != nil || r.Error == nil || r.Error.Code != c.Expect.Code || r.Error.Side != c.Expect.Side {
					t.Fatalf("exit %d %s", exit, out.String())
				}
				return
			}
			if exit != ExitOK || r.Verdict == nil || r.Verdict.Object != c.Expect.Object || !reflect.DeepEqual(r.Verdict.Fields, c.Expect.Fields) {
				t.Fatalf("exit %d %s", exit, out.String())
			}
		})
	}
}
