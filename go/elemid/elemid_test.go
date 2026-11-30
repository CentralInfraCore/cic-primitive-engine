package elemid

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type vectorCase struct {
	ID       string    `json:"id"`
	Keys     []KeySpec `json:"keys"`
	Elements []any     `json:"elements"`
	Expect   struct {
		Identities []string `json:"identities"`
		Error      string   `json:"error"`
	} `json:"expect"`
}

// loadVectors reads the shared vectors with numbers kept as json.Number.
func loadVectors(t *testing.T) []vectorCase {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/elemid/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc struct {
		Cases []vectorCase `json:"cases"`
	}
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 60 {
		t.Fatalf("only %d vectors: an empty corpus trivially passes", len(doc.Cases))
	}
	return doc.Cases
}

// permutations of 0..n-1.
func permutations(n int) [][]int {
	if n == 0 {
		return [][]int{{}}
	}
	var out [][]int
	var rec func(cur []int, used []bool)
	rec = func(cur []int, used []bool) {
		if len(cur) == n {
			out = append(out, append([]int(nil), cur...))
			return
		}
		for i := 0; i < n; i++ {
			if !used[i] {
				used[i] = true
				rec(append(cur, i), used)
				used[i] = false
			}
		}
	}
	rec(nil, make([]bool, n))
	return out
}

// Every shared vector, under every permutation of its elements, under the PoC numeric profile.
func TestSharedVectorsUnderEveryPermutation(t *testing.T) {
	for _, c := range loadVectors(t) {
		for _, perm := range permutations(len(c.Elements)) {
			elems := make([]any, len(perm))
			for i, p := range perm {
				elems[i] = c.Elements[p]
			}
			got := Identities(c.Keys, elems, ProfilePoC)
			if c.Expect.Error != "" {
				if got.Code != c.Expect.Error || got.Identities != nil {
					t.Errorf("%s %v: got %+v, want refusal %s", c.ID, perm, got, c.Expect.Error)
				}
				continue
			}
			want := make([]string, len(perm))
			for i, p := range perm {
				want[i] = c.Expect.Identities[p]
			}
			if got.Code != "" || !reflect.DeepEqual(got.Identities, want) {
				t.Errorf("%s %v: got %+v, want %v", c.ID, perm, got, want)
			}
		}
	}
}

// Without the PoC profile the ADR 0006 range (64 bits) applies.
func TestTheADRRangeWithoutTheProfile(t *testing.T) {
	keys := []KeySpec{{Name: "n", Type: "integer"}}
	num := func(s string) []any { return []any{map[string]any{"n": json.Number(s)}} }
	cases := []struct{ in, id, code string }{
		{"9007199254740992", "[{n=9007199254740992}]", ""},
		{"9223372036854775807", "[{n=9223372036854775807}]", ""},
		{"-9223372036854775808", "[{n=-9223372036854775808}]", ""},
		{"9223372036854775808", "", CodeIntegerRange},
		{"-9223372036854775809", "", CodeIntegerRange},
		{"007", "", CodeKeyType},
		{"-0", "", CodeKeyType},
		{"1e2", "", CodeKeyType},
		{"1.0", "", CodeKeyType},
	}
	for _, c := range cases {
		got := Identities(keys, num(c.in), ProfileADR)
		if got.Code != c.code || (c.code == "" && got.Identities[0] != c.id) {
			t.Errorf("%s: got %+v, want %s %s", c.in, got, c.id, c.code)
		}
	}
	// the profile boundary
	for in, want := range map[string]string{"9007199254740991": "", "-9007199254740991": "", "9007199254740992": CodeNumericProfile, "-9007199254740992": CodeNumericProfile} {
		if got := Identities(keys, num(in), ProfilePoC); got.Code != want {
			t.Errorf("profile %s: got %q want %q", in, got.Code, want)
		}
	}
}

// The identity is injective where the legacy text was not.
func TestTheLegacyCollisionsAreDistinctIdentities(t *testing.T) {
	two := []KeySpec{{Name: "name", Type: "string"}, {Name: "zone", Type: "string"}}
	a := Identities(two, []any{map[string]any{"name": "a", "zone": "b,zone=c"}}, ProfilePoC).Identities[0]
	b := Identities(two, []any{map[string]any{"name": "a,zone=b", "zone": "c"}}, ProfilePoC).Identities[0]
	if a == b {
		t.Fatalf("composite keys collide: %s", a)
	}
	s := Identities([]KeySpec{{Name: "k", Type: "string"}}, []any{map[string]any{"k": "100"}}, ProfilePoC).Identities[0]
	i := Identities([]KeySpec{{Name: "k", Type: "integer"}}, []any{map[string]any{"k": json.Number("100")}}, ProfilePoC).Identities[0]
	if s == i {
		t.Fatalf("string and integer keys collide: %s", s)
	}
}

// Several different faults in one list: the lowest phase decides, whatever the order.
func TestPhasePriorityIsIndependentOfPosition(t *testing.T) {
	keys := []KeySpec{{Name: "k", Type: "string"}}
	elems := []any{map[string]any{"k": "a"}, map[string]any{"k": "a"}, map[string]any{"x": 1}, map[string]any{"k": json.Number("5")}, "not-a-record"}
	for _, perm := range permutations(len(elems)) {
		list := make([]any, len(perm))
		for i, p := range perm {
			list[i] = elems[p]
		}
		if got := Identities(keys, list, ProfilePoC); got.Code != CodeNotRecord {
			t.Fatalf("%v: got %q, want the phase-3 code", perm, got.Code)
		}
	}
}

// A declaration fault beats any element fault; an empty list is accepted.
func TestDeclarationAndEmpty(t *testing.T) {
	if got := Identities([]KeySpec{{Name: "", Type: "string"}}, []any{map[string]any{}}, ProfilePoC); got.Code != CodeEmptyName {
		t.Errorf("got %q", got.Code)
	}
	if got := Identities([]KeySpec{{Name: "k", Type: "string"}}, nil, ProfilePoC); got.Code != "" || len(got.Identities) != 0 {
		t.Errorf("empty list: %+v", got)
	}
}
