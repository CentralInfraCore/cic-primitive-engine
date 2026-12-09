// Package elemid is the element identity of a keyed list, contract cic-elemid/1 (docs/ELEMENT-IDENTITY.md): the identity of an
// element is the canonical ADR 0006 selector text of its typed key components, e.g. [{key="env"}] or [{name="nic-0",zone="eu"}].
//
// It replaces, for protocol 2, the legacy collection.Collection.ElementKey, whose "k=v" text (Go's fmt %v) conflates types (100,
// "100", 100.0), is not injective for composite keys and renders a missing key as <nil>. The legacy code is untouched and stays
// the behaviour of protocol 1.
//
// Checks run in fixed phases over the WHOLE list and the lowest phase present decides the code, so the result never depends on the
// order of the elements.
package elemid

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// Contract names this identity contract.
const Contract = "cic-elemid/1"

// Codes are the ADR 0006/0007 codes of the Forms library, kept as they are, plus E_NUMERIC_PROFILE of cic-poc-numeric/1.
const (
	// CodeEmptyName: a key name is empty (phase 2).
	CodeEmptyName = "PATH_EMPTY_NAME"
	// CodeSyntax: a key name holds a control character (phase 2).
	CodeSyntax = "PATH_SYNTAX"
	// CodeKeyUnsupported: a key is declared with a type that has no encoding (phase 2).
	CodeKeyUnsupported = "PATH_KEY_UNSUPPORTED"
	// CodeNotRecord: an element is not an object (phase 3).
	CodeNotRecord = "UNSUPPORTED_SYNTAX"
	// CodeKeyMissing: a key field is absent (phase 4).
	CodeKeyMissing = "PATH_KEY_MISSING"
	// CodeKeyType: a key is null (phase 5) or not of its declared type (phase 6).
	CodeKeyType = "PATH_KEY_TYPE"
	// CodeNumericProfile: an integer key is outside the PoC numeric profile (phase 7).
	CodeNumericProfile = "E_NUMERIC_PROFILE"
	// CodeIntegerRange: an integer key does not fit 64 bits (phase 7, without the PoC profile).
	CodeIntegerRange = "PATH_INTEGER_RANGE"
	// CodeDuplicate: two elements have the same identity (phase 9).
	CodeDuplicate = "PATH_DUPLICATE_IDENTITY"
)

// phase is the check phase of a code; a lower phase wins, and inside a phase the smaller code.
var phase = map[string]int{
	CodeEmptyName: 2, CodeSyntax: 2, CodeKeyUnsupported: 2, CodeNotRecord: 3, CodeKeyMissing: 4, CodeKeyType: 6,
	CodeNumericProfile: 7, CodeIntegerRange: 7, CodeDuplicate: 9,
}

// Profile selects the integer range of an integer key.
type Profile int

const (
	// ProfileADR is the ADR 0006 range: signed 64 bits.
	ProfileADR Profile = iota
	// ProfilePoC is cic-poc-numeric/1: ±(2^53−1).
	ProfilePoC
)

// ProfileIDPoC is the identifier of the PoC numeric profile, carried in the plan digest and in the protocol 2 verdict.
const ProfileIDPoC = "cic-poc-numeric/1"

// PoCLimit is the largest magnitude of an integer under ProfilePoC.
const PoCLimit int64 = 1<<53 - 1

// KeySpec declares one key component, in the schema's order.
type KeySpec struct {
	// Name is the key field name.
	Name string `json:"name"`
	// Type is "string" or "integer".
	Type string `json:"type"`
}

// CheckDeclaration says why a key declaration is not valid ("" when it is): a name must be non-empty and free of control characters,
// a type must be "string" or "integer", and no name may be declared twice. It looks at the declaration only, never at a list, so that
// the validity of a declaration does not depend on the data (an empty or a missing list included).
func CheckDeclaration(keys []KeySpec) string {
	seen := map[string]bool{}
	for _, k := range keys {
		if _, code := nameText(k.Name); code != "" {
			return "the key name " + strconv.Quote(k.Name) + " is not valid (" + code + ")"
		}
		if k.Type != "string" && k.Type != "integer" {
			return "the key " + strconv.Quote(k.Name) + " is declared with the type " + strconv.Quote(k.Type) + ", which has no encoding"
		}
		if seen[k.Name] {
			return "the key " + strconv.Quote(k.Name) + " is declared twice"
		}
		seen[k.Name] = true
	}
	return ""
}

// Result is the identities of a list, or the one code that refuses it.
type Result struct {
	// Identities are the canonical selector texts, in element order; nil when Code is set.
	Identities []string
	// Code is the primary refusal code ("" when the list is accepted).
	Code string
}

// nameText is the ADR 0006 name: non-empty, no control character, a backslash before every punctuation character.
func nameText(n string) (string, string) {
	if n == "" {
		return "", CodeEmptyName
	}
	var b strings.Builder
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return "", CodeSyntax
		}
		if strings.ContainsRune(`\.[]{}=,`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String(), ""
}

// quote writes a string value with exactly one spelling (ADR 0006 "Values").
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// isCanonicalInt reports whether a JSON number token is an integer in its one spelling: 0 or -?[1-9][0-9]*.
func isCanonicalInt(s string) bool {
	if s == "0" {
		return true
	}
	s = strings.TrimPrefix(s, "-")
	if s == "" || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// component is the text of one key component of one element, or the code that refuses it.
func component(k KeySpec, elem any, p Profile) (string, string) {
	nm, code := nameText(k.Name)
	if code != "" {
		return "", code
	}
	if k.Type != "string" && k.Type != "integer" {
		return "", CodeKeyUnsupported
	}
	m, ok := elem.(map[string]any)
	if !ok {
		return "", CodeNotRecord
	}
	v, present := m[k.Name]
	if !present {
		return "", CodeKeyMissing
	}
	if v == nil {
		return "", CodeKeyType
	}
	if k.Type == "string" {
		s, ok := v.(string)
		if !ok {
			return "", CodeKeyType
		}
		return nm + "=" + quote(s), ""
	}
	n, ok := v.(json.Number)
	if !ok || !isCanonicalInt(n.String()) {
		return "", CodeKeyType
	}
	i, _ := new(big.Int).SetString(n.String(), 10)
	if p == ProfilePoC {
		if i.CmpAbs(big.NewInt(PoCLimit)) > 0 {
			return "", CodeNumericProfile
		}
	} else if !i.IsInt64() {
		return "", CodeIntegerRange
	}
	return nm + "=" + strconv.FormatInt(i.Int64(), 10), ""
}

// Identities computes the identity of every element of a keyed list, or refuses the list. Elements are decoded JSON (numbers as
// json.Number, so that no integer is rounded through float64).
func Identities(keys []KeySpec, elems []any, p Profile) Result {
	codes := map[string]bool{}
	ids := make([]string, len(elems))
	for i, e := range elems {
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			t, c := component(k, e, p)
			if c != "" {
				codes[c] = true
				continue
			}
			parts = append(parts, t)
		}
		if len(parts) == len(keys) {
			ids[i] = "[{" + strings.Join(parts, ",") + "}]"
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if seen[id] {
			codes[CodeDuplicate] = true
		}
		seen[id] = true
	}
	if len(codes) > 0 {
		list := make([]string, 0, len(codes))
		for c := range codes {
			list = append(list, c)
		}
		sort.Slice(list, func(a, b int) bool {
			if phase[list[a]] != phase[list[b]] {
				return phase[list[a]] < phase[list[b]]
			}
			return list[a] < list[b]
		})
		return Result{Code: list[0]}
	}
	return Result{Identities: ids}
}
