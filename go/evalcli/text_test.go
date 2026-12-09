package evalcli

import "testing"

func TestValidText(t *testing.T) {
	b := "\x5c" // one backslash, so that no tool reads the escapes of this file
	u := func(hex string) string { return b + "u" + hex }
	for name, tc := range map[string]struct {
		text string
		ok   bool
	}{
		"plain":                     {`x`, true},
		"a pair":                    {u("d83d") + u("de00"), true},
		"the edges of the ranges":   {u("d800") + u("dc00") + u("dbff") + u("dfff"), true},
		"just outside the ranges":   {u("d7ff") + u("e000"), true},
		"an escaped backslash":      {b + b + "ud800", true},
		"high at the end":           {u("d800"), false},
		"high then plain text":      {u("d800") + "x", false},
		"high then another escape":  {u("d800") + u("0041"), false},
		"high then high":            {u("d800") + u("d800"), false},
		"low alone":                 {u("dc00"), false},
		"last low alone":            {u("dfff"), false},
		"low after a complete pair": {u("d800") + u("dc00") + u("dc00"), false},
		"not UTF-8":                 {"\xff", false},
		"high then above the lows":  {u("d800") + u("e000"), false},
		"high then another letter":  {u("d800") + b + "ndc00", false},
		"high then no backslash":    {u("d800") + "xudc00", false},
	} {
		if err := validText([]byte(`"` + tc.text + `"`)); (err == nil) != tc.ok {
			t.Errorf("%s: %q: %v", name, tc.text, err)
		}
	}
}

// an escaped quote does not end the string, so what follows it is still checked
func TestValidTextAfterAnEscapedQuote(t *testing.T) {
	if validText([]byte("\"\x5c\"\x5cud800\"")) == nil {
		t.Error("a lone surrogate after an escaped quote passed")
	}
}

// a document that stops inside an escape is left to the decoder; the check must neither fail on it nor pass a lone surrogate
func TestValidTextOnTruncatedInput(t *testing.T) {
	b := "\x5c"
	for _, text := range []string{b, b + "u", b + "ud8", b + "u12"} {
		if err := validText([]byte(`"` + text)); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
	for _, text := range []string{b + "ud800", b + "ud800" + b, b + "ud800" + b + "udc0", b + "udc00"} {
		if validText([]byte(`"`+text)) == nil {
			t.Errorf("%q passed", text)
		}
	}
}
