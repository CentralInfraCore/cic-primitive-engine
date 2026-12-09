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
