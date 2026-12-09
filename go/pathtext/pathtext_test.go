package pathtext

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"reflect"
	"testing"
)

type vec struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Polarity string          `json:"polarity"`
	Path     string          `json:"path"`
	Segments json.RawMessage `json:"segments"`
	Expect   struct {
		Text     string `json:"text"`
		Code     string `json:"code"`
		Offset   *int   `json:"offset"`
		Segments []struct {
			Field string `json:"field"`
			Item  []struct {
				Name string          `json:"name"`
				Key  json.RawMessage `json:"key"`
			} `json:"item"`
		} `json:"segments"`
	} `json:"expect"`
}

func load(t *testing.T) []vec {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/paths/lexical-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc struct{ Cases []vec }
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 60 {
		t.Fatalf("only %d vectors: an empty corpus trivially passes", len(doc.Cases))
	}
	return doc.Cases
}

// segIn is a segment of a vector, as written.
type segIn = struct {
	Field string `json:"field"`
	Item  []struct {
		Name string          `json:"name"`
		Key  json.RawMessage `json:"key"`
	} `json:"item"`
}

// segsOf rebuilds segments from a vector's expected or input segment list.
func segsOf(t *testing.T, in []segIn) []Seg {
	t.Helper()
	var out []Seg
	for _, s := range in {
		if s.Item == nil {
			out = append(out, Seg{Field: s.Field})
			continue
		}
		var comps []Comp
		for _, c := range s.Item {
			var k struct {
				Type  string          `json:"type"`
				Value json.RawMessage `json:"value"`
			}
			if err := json.Unmarshal(c.Key, &k); err != nil {
				t.Fatal(err)
			}
			if k.Type == "string" {
				var str string
				_ = json.Unmarshal(k.Value, &str)
				comps = append(comps, Comp{Name: c.Name, Kind: "string", Str: str})
			} else if k.Type != "integer" {
				comps = append(comps, Comp{Name: c.Name, Kind: k.Type})
			} else {
				n, _ := new(big.Int).SetString(string(k.Value), 10)
				comps = append(comps, Comp{Name: c.Name, Kind: "integer", Int: n})
			}
		}
		out = append(out, Seg{IsItem: true, Item: comps})
	}
	return out
}

// every lexical vector of the Forms corpus: the parse cases (segments, or the code and offset) and the format cases.
func TestTheFormsLexicalVectors(t *testing.T) {
	parsed, formatted := 0, 0
	for _, v := range load(t) {
		switch v.Kind {
		case "path_parse":
			segs, err := Parse(v.Path)
			if v.Polarity == "negative" {
				if err == nil || err.Code != v.Expect.Code || err.Offset != *v.Expect.Offset {
					t.Errorf("%s %q: got %v %v, want %s at %d", v.ID, v.Path, segs, err, v.Expect.Code, *v.Expect.Offset)
				}
			} else {
				if err != nil {
					t.Errorf("%s %q: %v", v.ID, v.Path, err)
					continue
				}
				want := segsOf(t, v.Expect.Segments)
				if len(segs) == 0 && len(want) == 0 {
				} else if !reflect.DeepEqual(segs, want) {
					t.Errorf("%s %q: got %+v, want %+v", v.ID, v.Path, segs, want)
				}
				// format(parse(t)) == t
				back, ferr := Format(segs)
				if ferr != nil || back != v.Path {
					t.Errorf("%s: format(parse(%q)) = %q %v", v.ID, v.Path, back, ferr)
				}
			}
			parsed++
		case "path_format":
			var rawSegs []segIn
			if err := json.Unmarshal(v.Segments, &rawSegs); err != nil {
				t.Fatal(err)
			}
			text, err := Format(segsOf(t, rawSegs))
			if v.Polarity == "negative" {
				if err == nil || err.Code != v.Expect.Code {
					t.Errorf("%s: got %q %v, want %s", v.ID, text, err, v.Expect.Code)
				}
			} else if err != nil || text != v.Expect.Text {
				t.Errorf("%s: got %q %v, want %q", v.ID, text, err, v.Expect.Text)
			}
			formatted++
		}
	}
	if parsed < 57 || formatted < 9 {
		t.Fatalf("parsed %d, formatted %d: fewer than the corpus has", parsed, formatted)
	}
}

// Escapes, selectors and refusals beyond the corpus.
func TestStrictness(t *testing.T) {
	for _, bad := range []string{" $.a", "$.a[{k=\"v\"}", "$.a[{k=\"v\"}]x", "$.a[{k=\"\\U0041\"}]", "$.a[{k=-}]", "$.a[{k=+}]", "$[0]"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	segs, err := Parse(`$.tags[{key="env"}].value`)
	if err != nil || len(segs) != 3 || !segs[1].IsItem || segs[1].Item[0].Str != "env" {
		t.Fatalf("%v %v", segs, err)
	}
	if got, _ := Format(segs); got != `$.tags[{key="env"}].value` {
		t.Errorf("round trip: %q", got)
	}
	if _, err := Format([]Seg{{IsItem: true}}); err == nil {
		t.Error("an empty selector was formatted")
	}
	if _, err := Format([]Seg{{Field: "a"}, {IsItem: true, Item: []Comp{{Name: "k", Kind: "string"}, {Name: "k", Kind: "string"}}}}); err == nil || err.Code != CodeDuplicateComponent {
		t.Errorf("duplicate component names were formatted: %v", err)
	}
}

// Only the lowercase writing of a control character without a short escape is canonical: two hexadecimal digits, no sign, no space. The
// Rust reader refuses the same texts (engine/tests/pathtext_edges.rs).
func TestOnlyTheCanonicalU00xxEscapeIsRead(t *testing.T) {
	for _, bad := range []string{
		`\u001F`, `\u0008`, `\u0009`, `\u000a`, `\u000c`, `\u000d`, `\u0020`, `\u0101`, `\u1001`, `\u00zz`, `\u00`, `\u`, `\/`,
		`\u00+1`, `\u00-1`, `\u00+a`, `\u0+01`, `\u00 1`,
	} {
		if _, err := Parse(`$.t[{k="a` + bad + `b"}]`); err == nil || err.Code != CodeNonCanonical {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if segs, err := Parse(`$.t[{k="a\u001fb"}]`); err != nil || len(segs) != 2 {
		t.Errorf("a canonical escape: %v %v", segs, err)
	}
}
