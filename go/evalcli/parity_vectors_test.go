package evalcli

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// fixtures/parity/vectors.json holds requests the Go and the Rust command answer the same way: a refusal by exit, code and side, a
// success by the whole response (without the engine member). The Rust command reads the same file (cli/tests/parity_vectors.rs).
func TestParityVectors(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/parity/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name    string `json:"name"`
			Request string `json:"request"`
			Expect  struct {
				Exit     int                    `json:"exit"`
				Code     string                 `json:"code"`
				Side     string                 `json:"side"`
				Response map[string]interface{} `json:"response"`
			} `json:"expect"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 20 {
		t.Fatalf("only %d cases: an empty corpus trivially passes", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var out bytes.Buffer
			exit := Run(bytes.NewReader([]byte(c.Request)), &out, Options{})
			var got map[string]interface{}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
			if exit != c.Expect.Exit {
				t.Fatalf("exit %d, want %d: %s", exit, c.Expect.Exit, out.String())
			}
			if c.Expect.Exit == 0 {
				delete(got, "engine")
				if !reflect.DeepEqual(got, c.Expect.Response) {
					t.Fatalf("response differs:\n got %s\nwant %v", out.String(), c.Expect.Response)
				}
				return
			}
			e, _ := got["error"].(map[string]interface{})
			code, _ := e["code"].(string)
			side, _ := e["side"].(string)
			if code != c.Expect.Code || side != c.Expect.Side {
				t.Fatalf("code %q side %q, want %q %q: %s", code, side, c.Expect.Code, c.Expect.Side, out.String())
			}
		})
	}
}
