package evalcli

import (
	"strings"
	"testing"
)

func nested(levels int) []byte {
	return []byte(strings.Repeat("[", levels) + strings.Repeat("]", levels))
}

// The limit is 256 container levels counted from the root; the same cases are pinned for the Rust command in cli/src/eval.rs.
func TestNestingLimitIs256FromTheRoot(t *testing.T) {
	for levels, tooDeep := range map[int]bool{255: false, 256: false, 257: true} {
		if got := nestsTooDeep(nested(levels)); got != tooDeep {
			t.Errorf("%d levels: nestsTooDeep = %v, want %v", levels, got, tooDeep)
		}
	}
}

func TestNestingClosingGivesTheLevelBack(t *testing.T) {
	if nestsTooDeep([]byte(strings.Repeat("[]", 300))) {
		t.Error("300 sibling arrays are one level deep, not 300")
	}
}

func TestNestingBracketsInAStringDoNotCount(t *testing.T) {
	if nestsTooDeep([]byte(`["` + strings.Repeat("[", 400) + `"]`)) {
		t.Error("brackets inside a string counted as levels")
	}
	if nestsTooDeep([]byte(`["\"` + strings.Repeat("[", 400) + `"]`)) {
		t.Error("an escaped quote ended the string")
	}
}

// A string ends at its closing quote and what follows it is counted; an escaped quote does not end it, an escaped backslash does not escape the
// quote after it. The same cases are pinned for the Rust command in cli/src/eval.rs.
func TestNestingStringEnds(t *testing.T) {
	open := strings.Repeat("[", 256)
	for name, c := range map[string]struct {
		doc     string
		tooDeep bool
	}{
		"closing quote":              {`["a"` + open, true},
		"escaped backslash":          {`["a\\"` + open, true},
		"escaped quote stays inside": {`["a\"` + strings.Repeat("[", 400), false},
		"escape is one byte":         {`["\""` + open, true},
	} {
		if got := nestsTooDeep([]byte(c.doc)); got != c.tooDeep {
			t.Errorf("%s: nestsTooDeep = %v, want %v", name, got, c.tooDeep)
		}
	}
}

func TestNestingBracesGiveTheLevelBackAndAStrayCloserIsIgnored(t *testing.T) {
	if nestsTooDeep([]byte(strings.Repeat("{}", 300))) {
		t.Error("300 sibling objects are one level deep, not 300")
	}
	if nestsTooDeep([]byte("]}]}")) {
		t.Error("a stray closer counted as a level")
	}
	if nestsTooDeep([]byte("]]]" + strings.Repeat("[", 256))) {
		t.Error("stray closers must not lower the depth below zero")
	}
}
