package evalcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
)

// The standard JSON decoder matches member names case-insensitively, keeps the last of a repeated member and leaves a missing member
// at its zero value. For a protocol whose request is bound to a digest, and which a second implementation must read the same way,
// that is a hole: the same bytes would mean different things. checkShape therefore refuses, before any decoding into the request
// structures: a repeated member name at any depth, a member whose name differs in case from the declared one, an undeclared
// member, and a declared member that is missing (every declared member of the protocol 2 request is required).

// noDuplicates scans the token stream and refuses a repeated member name in any object.
func noDuplicates(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var walk func() error
	walk = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch d {
		case '{':
			seen := map[string]bool{}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return err
				}
				name, _ := k.(string)
				if seen[name] {
					return fmt.Errorf("the member %q is repeated", name)
				}
				seen[name] = true
				if err := walk(); err != nil {
					return err
				}
			}
		case '[':
			for dec.More() {
				if err := walk(); err != nil {
					return err
				}
			}
		}
		_, err = dec.Token() // the closing delimiter
		return err
	}
	if err := walk(); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("data after the document")
	}
	return nil
}

// tagNames maps the JSON member names of a struct type to their field types.
func tagNames(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			name = t.Field(i).Name
		}
		out[name] = t.Field(i).Type
	}
	return out
}

// checkAgainst compares a decoded value with the declared type: exact member names, all of them present, recursively.
func checkAgainst(v interface{}, t reflect.Type, path string) error {
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]interface{})
		if !ok {
			return fmt.Errorf("%s must be an object", path)
		}
		want := tagNames(t)
		for k := range obj {
			if _, ok := want[k]; !ok {
				return fmt.Errorf("%s has the undeclared member %q (member names are case-exact)", path, k)
			}
		}
		declared := make([]string, 0, len(want))
		for k := range want {
			declared = append(declared, k)
		}
		sort.Strings(declared) // the first missing member is named in a fixed order
		for _, k := range declared {
			ft := want[k]
			m, ok := obj[k]
			if !ok {
				return fmt.Errorf("%s lacks the member %q", path, k)
			}
			// a required text or number that is null is a missing one (the states, a map, may be null: they are judged later)
			if m == nil && (ft.Kind() == reflect.String || ft.Kind() == reflect.Int) {
				return fmt.Errorf("%s.%s must not be null", path, k)
			}
			if err := checkAgainst(m, ft, path+"."+k); err != nil {
				return err
			}
		}
	case reflect.Slice:
		arr, ok := v.([]interface{})
		if !ok {
			return fmt.Errorf("%s must be an array", path)
		}
		for i, e := range arr {
			if err := checkAgainst(e, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// unambiguous refuses what would make the protocol 1 decoder drop a value: a repeated member name in any object, and a
// member whose name is a declared one in another case. Unlike checkShape it does not ask for every declared member.
func unambiguous(raw []byte, t reflect.Type) error {
	if err := noDuplicates(raw); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return err
	}
	return exactNames(v, t, "$")
}

// exactNames walks the declared structures and lists of t and refuses a member name that is not declared exactly.
func exactNames(v interface{}, t reflect.Type, path string) error {
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]interface{})
		if !ok {
			return nil // the decoder has judged the type
		}
		want := tagNames(t)
		names := make([]string, 0, len(obj))
		for k := range obj {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			ft, ok := want[k]
			if !ok {
				return fmt.Errorf("%s has the undeclared member %q (member names are case-exact)", path, k)
			}
			if err := exactNames(obj[k], ft, path+"."+k); err != nil {
				return err
			}
		}
	case reflect.Slice:
		arr, _ := v.([]interface{})
		for i, e := range arr {
			if err := exactNames(e, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkShape is the strict pre-check of a protocol 2 request document.
func checkShape(raw []byte) error {
	if err := noDuplicates(raw); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return err
	}
	return checkAgainst(v, reflect.TypeOf(requestWireV2{}), "$")
}
