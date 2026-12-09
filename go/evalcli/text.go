package evalcli

import (
	"errors"
	"strconv"
	"unicode/utf8"
)

// validText refuses bytes the standard JSON decoder would silently rewrite into U+FFFD: invalid UTF-8, and a "\u" escape of
// a surrogate without its pair. Two different values would otherwise compare as equal. The Rust command refuses both.
func validText(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("the request is not valid UTF-8")
	}
	// A backslash stands only inside a string of a JSON document; anything else is refused by the decoder.
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		u, ok := escapedUnit(raw[i:])
		switch {
		case !ok:
			i++ // another escape: its second byte starts nothing
		case u >= 0xDC00 && u <= 0xDFFF:
			return errors.New("the request holds a low surrogate without its pair")
		case u >= 0xD800 && u <= 0xDBFF:
			low, paired := escapedUnit(raw[i+6:])
			if !paired || low < 0xDC00 || low > 0xDFFF {
				return errors.New("the request holds a high surrogate without its pair")
			}
			i += 11
		}
	}
	return nil
}

// escapedUnit reads the code unit of the "\uXXXX" escape that s starts with.
func escapedUnit(s []byte) (uint64, bool) {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return 0, false
	}
	n, err := strconv.ParseUint(string(s[2:6]), 16, 16)
	return n, err == nil
}
