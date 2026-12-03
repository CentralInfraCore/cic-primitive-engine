// Package pathtext is the strict text of a logical path, ADR 0006 (cic-primitive-forms docs/adr/0006-logical-path-grammar.md):
// one canonical writing, parsed and formatted without ever guessing, so that format(parse(t)) == t for every accepted text.
//
//	path      = "$" { "." name | selector }       ; a selector directly follows a name
//	selector  = "[{" component { "," component } "}]"
//	component = name "=" ( string | integer )
//
// It is the path nyelvtan of cic-path/1 (protocol 2). Lexical only: it knows no schema. Offsets are in characters (runes).
// The vectors are the lexical cases of the Forms corpus (fixtures/paths/lexical-vectors.json).
package pathtext

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Codes of the path grammar (Forms ADR 0006/0007).
const (
	// CodeSyntax: a syntax error.
	CodeSyntax = "PATH_SYNTAX"
	// CodeEmptyName: a name is empty.
	CodeEmptyName = "PATH_EMPTY_NAME"
	// CodeBadEscape: a backslash before a character that is not escapable.
	CodeBadEscape = "PATH_BAD_ESCAPE"
	// CodeIndexSelector: an index selector such as [0].
	CodeIndexSelector = "PATH_INDEX_SELECTOR"
	// CodeDuplicateComponent: a component name repeats inside one selector.
	CodeDuplicateComponent = "PATH_DUPLICATE_COMPONENT"
	// CodeNonCanonical: a valid reading that is not the one canonical writing.
	CodeNonCanonical = "PATH_NONCANONICAL"
	// CodeIntegerRange: an integer outside signed 64 bits.
	CodeIntegerRange = "PATH_INTEGER_RANGE"
	// CodeKeyUnsupported: a key value type that has no encoding.
	CodeKeyUnsupported = "PATH_KEY_UNSUPPORTED"
)

// escapable are the characters a backslash may precede, in names.
const escapable = `\.[]{}=,`

// Comp is one key component of a list element selector: a name and a typed value, a string or an integer.
type Comp struct {
	// Name is the key field name.
	Name string
	// Kind is "string" or "integer"; anything else has no encoding.
	Kind string
	// Str is the value of a string component.
	Str string
	// Int is the value of an integer component.
	Int *big.Int
}

// Seg is a path segment: a field, or the selector of one list element.
type Seg struct {
	// Field is the field name of a field segment.
	Field string
	// Item is the key components of an element selector.
	Item []Comp
	// IsItem tells a selector from a field.
	IsItem bool
}

// Error is a refusal with its code and, when parsing, the character offset.
type Error struct {
	// Code is the refusal code.
	Code string
	// Offset is the character offset in the text; -1 when formatting.
	Offset int
}

// Error renders the refusal.
func (e *Error) Error() string { return fmt.Sprintf("%s at %d", e.Code, e.Offset) }

// parser walks the characters of one text.
type parser struct{ r []rune }

// fail builds a parse error at an offset.
func (p *parser) fail(code string, at int) *Error { return &Error{Code: code, Offset: at} }

// Parse reads the canonical text of a path into segments; any other writing is refused.
func Parse(text string) ([]Seg, *Error) {
	p := &parser{r: []rune(text)}
	if len(p.r) == 0 || p.r[0] != '$' {
		return nil, p.fail(CodeSyntax, 0)
	}
	var segs []Seg
	afterName := false // a selector may only directly follow a field name
	i := 1
	for i < len(p.r) {
		switch p.r[i] {
		case '.':
			name, next, err := p.name(i+1, false)
			if err != nil {
				return nil, err
			}
			segs, i, afterName = append(segs, Seg{Field: name}), next, true
		case '[':
			if !afterName {
				return nil, p.fail(CodeSyntax, i)
			}
			item, next, err := p.selector(i)
			if err != nil {
				return nil, err
			}
			segs, i, afterName = append(segs, Seg{Item: item, IsItem: true}), next, false
		default:
			return nil, p.fail(CodeSyntax, i)
		}
	}
	return segs, nil
}

// name reads a field name, or the name of a selector component; the character that ends it is not consumed.
func (p *parser) name(start int, inSelector bool) (string, int, *Error) {
	var b strings.Builder
	i := start
	for i < len(p.r) {
		c := p.r[i]
		switch {
		case c == '\\':
			if i+1 >= len(p.r) || !strings.ContainsRune(escapable, p.r[i+1]) {
				return "", 0, p.fail(CodeBadEscape, i)
			}
			b.WriteRune(p.r[i+1])
			i += 2
			continue
		case c < 0x20 || c == 0x7f:
			return "", 0, p.fail(CodeSyntax, i)
		case (!inSelector && (c == '.' || c == '[')) || (inSelector && c == '='):
			if b.Len() == 0 {
				return "", 0, p.fail(CodeEmptyName, start)
			}
			return b.String(), i, nil
		case strings.ContainsRune(escapable, c):
			return "", 0, p.fail(CodeSyntax, i)
		}
		b.WriteRune(c)
		i++
	}
	if b.Len() == 0 {
		return "", 0, p.fail(CodeEmptyName, start)
	}
	return b.String(), i, nil
}

// selector reads one element selector starting at the '[' at index at.
func (p *parser) selector(at int) ([]Comp, int, *Error) {
	i := at + 1
	if i < len(p.r) && (p.r[i] >= '0' && p.r[i] <= '9' || (p.r[i] == '-' && i+1 < len(p.r) && p.r[i+1] >= '0' && p.r[i+1] <= '9')) {
		return nil, 0, p.fail(CodeIndexSelector, at)
	}
	if i >= len(p.r) || p.r[i] != '{' {
		return nil, 0, p.fail(CodeSyntax, i)
	}
	i++
	if i < len(p.r) && p.r[i] == '}' {
		return nil, 0, p.fail(CodeSyntax, i)
	}
	var comps []Comp
	seen := map[string]bool{}
	for {
		nameAt := i
		name, next, err := p.name(i, true)
		if err != nil {
			return nil, 0, err
		}
		if seen[name] {
			return nil, 0, p.fail(CodeDuplicateComponent, nameAt)
		}
		seen[name] = true
		if next >= len(p.r) || p.r[next] != '=' {
			return nil, 0, p.fail(CodeSyntax, next)
		}
		c, after, err := p.value(name, next+1)
		if err != nil {
			return nil, 0, err
		}
		comps = append(comps, c)
		i = after
		if i >= len(p.r) {
			return nil, 0, p.fail(CodeSyntax, i)
		}
		if p.r[i] == ',' {
			i++
			continue
		}
		if p.r[i] != '}' {
			return nil, 0, p.fail(CodeSyntax, i)
		}
		i++
		if i >= len(p.r) || p.r[i] != ']' {
			return nil, 0, p.fail(CodeSyntax, i)
		}
		return comps, i + 1, nil
	}
}

// value reads a quoted string or an integer for the component name starting at index i.
func (p *parser) value(name string, i int) (Comp, int, *Error) {
	if i >= len(p.r) {
		return Comp{}, 0, p.fail(CodeSyntax, i)
	}
	if p.r[i] == '"' {
		s, next, err := p.str(i)
		return Comp{Name: name, Kind: "string", Str: s}, next, err
	}
	if p.r[i] == '+' || p.r[i] == '-' || (p.r[i] >= '0' && p.r[i] <= '9') {
		start := i
		if p.r[i] == '+' || p.r[i] == '-' {
			i++
		}
		digits := i
		for i < len(p.r) && p.r[i] >= '0' && p.r[i] <= '9' {
			i++
		}
		if i == digits {
			return Comp{}, 0, p.fail(CodeSyntax, start)
		}
		tok := string(p.r[start:i])
		if !canonicalInt(tok) {
			return Comp{}, 0, p.fail(CodeNonCanonical, start)
		}
		n, _ := new(big.Int).SetString(tok, 10)
		if !n.IsInt64() {
			return Comp{}, 0, p.fail(CodeIntegerRange, start)
		}
		return Comp{Name: name, Kind: "integer", Int: n}, i, nil
	}
	return Comp{}, 0, p.fail(CodeSyntax, i)
}

// canonicalInt reports whether an integer token has its one writing: 0 or -?[1-9][0-9]*.
func canonicalInt(s string) bool {
	if s == "0" {
		return true
	}
	s = strings.TrimPrefix(s, "-")
	return s != "" && s[0] >= '1' && s[0] <= '9' && !strings.ContainsAny(s, "+-")
}

// str reads a double-quoted string starting at the quote at index i, accepting only the canonical writing.
func (p *parser) str(i int) (string, int, *Error) {
	var b strings.Builder
	i++
	for i < len(p.r) {
		c := p.r[i]
		switch {
		case c == '"':
			return b.String(), i + 1, nil
		case c == '\\':
			if i+1 >= len(p.r) {
				return "", 0, p.fail(CodeSyntax, len(p.r))
			}
			switch e := p.r[i+1]; e {
			case '"', '\\':
				b.WriteRune(e)
				i += 2
			case 'b':
				b.WriteByte('\b')
				i += 2
			case 'f':
				b.WriteByte('\f')
				i += 2
			case 'n':
				b.WriteByte('\n')
				i += 2
			case 'r':
				b.WriteByte('\r')
				i += 2
			case 't':
				b.WriteByte('\t')
				i += 2
			case 'u':
				r, ok := p.unicode(i)
				if !ok {
					return "", 0, p.fail(CodeNonCanonical, i)
				}
				b.WriteRune(r)
				i += 6
			case '/':
				return "", 0, p.fail(CodeNonCanonical, i)
			default:
				return "", 0, p.fail(CodeBadEscape, i)
			}
		case c < 0x20:
			return "", 0, p.fail(CodeSyntax, i)
		default:
			b.WriteRune(c)
			i++
		}
	}
	return "", 0, p.fail(CodeSyntax, len(p.r))
}

// unicode reads the \u00xx escape at index i: canonical only for a control character without a short escape, in lowercase hex.
func (p *parser) unicode(i int) (rune, bool) {
	if i+6 > len(p.r) || p.r[i+2] != '0' || p.r[i+3] != '0' {
		return 0, false
	}
	hex := string(p.r[i+4 : i+6])
	if hex != strings.ToLower(hex) {
		return 0, false
	}
	v, err := strconv.ParseUint(hex, 16, 8)
	if err != nil || v >= 0x20 {
		return 0, false
	}
	switch v {
	case '\b', '\f', '\n', '\r', '\t':
		return 0, false
	}
	return rune(v), true
}

// nameText writes a name: non-empty, no control character, a backslash before every punctuation character.
func nameText(n string) (string, *Error) {
	if n == "" {
		return "", &Error{Code: CodeEmptyName, Offset: -1}
	}
	var b strings.Builder
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return "", &Error{Code: CodeSyntax, Offset: -1}
		}
		if strings.ContainsRune(escapable, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String(), nil
}

// quote writes a string value with exactly one spelling.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Format writes segments as the canonical text of a path.
func Format(segs []Seg) (string, *Error) {
	var b strings.Builder
	b.WriteByte('$')
	for _, s := range segs {
		if !s.IsItem {
			n, err := nameText(s.Field)
			if err != nil {
				return "", err
			}
			b.WriteString("." + n)
			continue
		}
		if len(s.Item) == 0 {
			return "", &Error{Code: CodeSyntax, Offset: -1}
		}
		b.WriteString("[{")
		seen := map[string]bool{}
		for i, c := range s.Item {
			n, err := nameText(c.Name)
			if err != nil {
				return "", err
			}
			if seen[c.Name] {
				return "", &Error{Code: CodeDuplicateComponent, Offset: -1}
			}
			seen[c.Name] = true
			if i > 0 {
				b.WriteByte(',')
			}
			switch c.Kind {
			case "string":
				b.WriteString(n + "=" + quote(c.Str))
			case "integer":
				if c.Int == nil || !c.Int.IsInt64() {
					return "", &Error{Code: CodeIntegerRange, Offset: -1}
				}
				b.WriteString(n + "=" + c.Int.String())
			default:
				return "", &Error{Code: CodeKeyUnsupported, Offset: -1}
			}
		}
		b.WriteString("}]")
	}
	return b.String(), nil
}
