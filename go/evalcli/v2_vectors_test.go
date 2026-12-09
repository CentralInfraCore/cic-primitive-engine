package evalcli

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The shared protocol 2 vectors (fixtures/verdict-v2/vectors.json): a success must reproduce the whole recorded response (without the
// engine member), a refusal its exit code, error code and side. The Rust command and the Python digest reference are checked against
// the same file.
func TestSharedProtocol2Vectors(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/verdict-v2/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name    string `json:"name"`
			Request string `json:"request"`
			Expect  struct {
				Exit     int                    `json:"exit"`
				Response map[string]interface{} `json:"response"`
				Code     string                 `json:"code"`
				Side     string                 `json:"side"`
			} `json:"expect"`
		} `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 40 {
		t.Fatalf("only %d vectors: an empty corpus trivially passes", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		var out bytes.Buffer
		code := Run(strings.NewReader(c.Request), &out, Options{})
		var got map[string]interface{}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if id, ok := got["engine"].(map[string]interface{}); !ok || id["version"] != "0.3.0" {
			t.Errorf("%s: engine identity %v, want version 0.3.0", c.Name, got["engine"])
		}
		delete(got, "engine")
		if code != c.Expect.Exit {
			t.Errorf("%s: exit %d, want %d", c.Name, code, c.Expect.Exit)
			continue
		}
		if c.Expect.Exit == 0 {
			if !reflect.DeepEqual(got, c.Expect.Response) {
				t.Errorf("%s: response differs\n got %v\nwant %v", c.Name, got, c.Expect.Response)
			}
			continue
		}
		e, _ := got["error"].(map[string]interface{})
		side, _ := e["side"].(string)
		if e["code"] != c.Expect.Code || side != c.Expect.Side {
			t.Errorf("%s: error %v, want %s side %q", c.Name, e, c.Expect.Code, c.Expect.Side)
		}
	}
}
