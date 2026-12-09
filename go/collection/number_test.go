package collection

import (
	"encoding/json"
	"testing"
)

// A decoded number is written by its value wherever it stands, and one outside the float range has no text.
func TestGoDisplayReadsNumbersByValue(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	for _, c := range []struct {
		value interface{}
		want  string
		ok    bool
	}{
		{n("1.0"), "1", true},
		{n("-0"), "0", true},
		{n("9007199254740993"), "9007199254740993", true},
		{[]interface{}{n("1e1"), []interface{}{n("2.50")}}, "[10 [2.5]]", true},
		{map[string]interface{}{"a": n("1E+2")}, "map[a:100]", true},
		{n("1e400"), "", false},
		{[]interface{}{n("-1e400")}, "", false},
		{map[string]interface{}{"a": n("1e400")}, "", false},
	} {
		got, ok := GoDisplay(c.value)
		if got != c.want || ok != c.ok {
			t.Errorf("%#v: got %q %v, want %q %v", c.value, got, ok, c.want, c.ok)
		}
	}
}
