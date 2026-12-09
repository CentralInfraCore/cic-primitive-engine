package evalcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// respond runs a request through the command and returns the exit code, the error code and the verdict (object and fields).
func respond(t *testing.T, req string) (exit int, code, object string, fields map[string]string) {
	t.Helper()
	var out bytes.Buffer
	exit = Run(bytes.NewReader([]byte(req)), &out, Options{})
	var r struct {
		Verdict *struct {
			Object string            `json:"object"`
			Fields map[string]string `json:"fields"`
		} `json:"verdict"`
		Error *errorWire `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if r.Error != nil {
		code = r.Error.Code
	}
	if r.Verdict != nil {
		object, fields = r.Verdict.Object, r.Verdict.Fields
	}
	return exit, code, object, fields
}

// The names of the members of a nested structure are case-exact, in both protocols, at every depth and in lists (r6: the recursion of
// exactNames and checkShape could be left out without a test failing).
func TestNestedMemberNamesAreCaseExact(t *testing.T) {
	const v2head = `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{"a":1},"observed":{"a":1},`
	for name, req := range map[string]string{
		"v1 plan scalar path":   `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[],"plan":{"scalars":[{"Path":"a","compare":"exact"}],"collections":[]}}`,
		"v1 plan compare":       `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[],"plan":{"scalars":[{"path":"a","Compare":"exact"}],"collections":[]}}`,
		"v1 observation entry":  `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[{"Path":"a","coverage":"observed"}],"plan":{"scalars":[{"path":"a","compare":"exact"}],"collections":[]}}`,
		"v1 plan member":        `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[],"plan":{"Scalars":[{"path":"a","compare":"exact"}],"collections":[]}}`,
		"v1 collection element": `{"protocol":1,"intent":{"l":[]},"observed":{"l":[]},"observation":[],"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"Path":"v","compare":"exact"}]}]}}`,
		"v2 plan scalar path":   v2head + `"observation":[],"plan":{"scalars":[{"Path":"$.a","compare":"exact"}],"collections":[]}}`,
		"v2 observation entry":  v2head + `"observation":[{"Path":"$.a","coverage":"observed"}],"plan":{"scalars":[{"path":"$.a","compare":"exact"}],"collections":[]}}`,
		"v2 key declaration":    v2head + `"observation":[],"plan":{"scalars":[],"collections":[{"path":"$.l","keys":[{"Name":"k","type":"string"}],"elements":[{"path":"$.v","compare":"exact"}]}]}}`,
		"v2 element field":      v2head + `"observation":[],"plan":{"scalars":[],"collections":[{"path":"$.l","keys":[{"name":"k","type":"string"}],"elements":[{"path":"$.v","Compare":"exact"}]}]}}`,
	} {
		if exit, code, _, _ := respond(t, req); exit != ExitRejected || code != CodeRequestInvalid {
			t.Errorf("%s: exit %d %q", name, exit, code)
		}
	}
}

// A member of the wrong type, or a protocol that is not a number, is a request that cannot be decoded: E_REQUEST_INVALID (exit 3).
func TestAMemberOfTheWrongTypeIsARequestInvalid(t *testing.T) {
	const tail = `"plan":{"scalars":[],"collections":[]}}`
	for name, req := range map[string]string{
		"v1 observation is a number": `{"protocol":1,"intent":{},"observed":{},"observation":5,` + tail,
		"v1 plan is a list":          `{"protocol":1,"intent":{},"observed":{},"observation":[],"plan":[]}`,
		"v1 intent is a string":      `{"protocol":1,"intent":"x","observed":{},"observation":[],` + tail,
		"v1 protocol is a string":    `{"protocol":"1","intent":{},"observed":{},"observation":[],` + tail,
		"v1 path is a number":        `{"protocol":1,"intent":{},"observed":{},"observation":[{"path":1,"coverage":"observed"}],` + tail,
		"v1 coverage is a list":      `{"protocol":1,"intent":{},"observed":{},"observation":[{"path":"a","coverage":[]}],` + tail,
		"v1 keys is a string":        `{"protocol":1,"intent":{},"observed":{},"observation":[],"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":"k","elements":[]}]}}`,
		"v2 observation is a number": `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{},"observed":{},"observation":5,` + tail,
		"v2 plan is a list":          `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{},"observed":{},"observation":[],"plan":[]}`,
		"v2 path_scheme is a number": `{"protocol":2,"path_scheme":1,"identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{},"observed":{},"observation":[],` + tail,
	} {
		if exit, code, _, _ := respond(t, req); exit != ExitRejected || code != CodeRequestInvalid {
			t.Errorf("%s: exit %d %q", name, exit, code)
		}
	}
}

// A nested scalar whose parent has an entry of its own that agrees with the value is compared: the check of the recorded ancestor passes
// and the evaluation goes on (r6: a mutant that returned an empty verdict from there survived).
func TestANestedScalarBelowARecordedAgreeingParentIsCompared(t *testing.T) {
	req := `{"protocol":1,"intent":{"a":{"b":1}},"observed":{"a":{"b":1}},` +
		`"observation":[{"path":"a","coverage":"observed"},{"path":"a/b","coverage":"observed"}],` +
		`"plan":{"scalars":[{"path":"a/b","compare":"exact"}],"collections":[]}}`
	exit, code, object, fields := respond(t, req)
	if exit != ExitOK || code != "" || object != "CONFORMANT" || !reflect.DeepEqual(fields, map[string]string{"a/b": "CONFORMANT"}) {
		t.Fatalf("exit %d %q %q %v", exit, code, object, fields)
	}
	req = `{"protocol":1,"intent":{"a":{"b":1}},"observed":{"a":{"b":2}},` +
		`"observation":[{"path":"a","coverage":"observed"},{"path":"a/b","coverage":"observed"}],` +
		`"plan":{"scalars":[{"path":"a/b","compare":"exact"}],"collections":[]}}`
	exit, _, object, fields = respond(t, req)
	if exit != ExitOK || object != "DRIFT" || !reflect.DeepEqual(fields, map[string]string{"a/b": "DRIFT"}) {
		t.Fatalf("exit %d %q %v", exit, object, fields)
	}
}

// Protocol 2 plan validation and request reading, reached through the command (r6 survivors that the parity matrix showed to be
// observable): a path planned twice, a collection without a key, a repeated key name, a list that is not there, a bool key,
// numbers of the request read as numbers, a null where an array is required.
func TestProtocol2PlanAndReadingAreObservable(t *testing.T) {
	const head = `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1",`
	list := `{"l":[{"k":"a","v":1}]}`
	coll := func(keys, extra string) string {
		return `"plan":{"scalars":[` + extra + `],"collections":[{"path":"$.l","keys":` + keys + `,"elements":[{"path":"$.v","compare":"exact"}]}]}}`
	}
	str := `[{"name":"k","type":"string"}]`
	obs := `"observation":[{"path":"$.l","coverage":"observed"}],`
	for _, c := range []struct {
		name, req, code string
		exit            int
	}{
		{"a collection and a scalar on one path", head + `"intent":` + list + `,"observed":` + list + `,` + obs + coll(str, `{"path":"$.l","compare":"exact"}`), "E_PLAN_INVALID", 3},
		{"a collection planned twice", head + `"intent":` + list + `,"observed":` + list + `,` + obs +
			`"plan":{"scalars":[],"collections":[{"path":"$.l","keys":` + str + `,"elements":[{"path":"$.v","compare":"exact"}]},{"path":"$.l","keys":` + str + `,"elements":[{"path":"$.v","compare":"exact"}]}]}}`, "E_PLAN_INVALID", 3},
		{"no key, with the lists empty", head + `"intent":{"l":[]},"observed":{"l":[]},` + obs + coll(`[]`, ``), "E_PLAN_INVALID", 3},
		{"no key, with no list at all", head + `"intent":{},"observed":{},"observation":[],` + coll(`[]`, ``), "E_PLAN_INVALID", 3},
		{"keys null", head + `"intent":` + list + `,"observed":` + list + `,` + obs + coll(`null`, ``), "E_REQUEST_INVALID", 3},
		{"observation null", head + `"intent":` + list + `,"observed":` + list + `,"observation":null,` + coll(str, ``), "E_REQUEST_INVALID", 3},
		{"a bool as a key value", head + `"intent":{"l":[{"k":true,"v":1}]},"observed":{"l":[{"k":true,"v":1}]},` + obs + coll(str, ``), "PATH_KEY_TYPE", 3},
		{"a number past the profile in a value", head + `"intent":{"n":100000000000000000000000000000},"observed":{"n":1},"observation":[],"plan":{"scalars":[],"collections":[]}}`, "E_NUMERIC_PROFILE", 3},
		{"a number past the profile as a key", head + `"intent":{"l":[{"k":100000000000000000000000000000,"v":1}]},"observed":{"l":[]},` + obs + coll(`[{"name":"k","type":"integer"}]`, ``), "E_NUMERIC_PROFILE", 3},
		{"the parent of a collection is not an object", head + `"intent":{"n":1},"observed":{"n":1},"observation":[],"plan":{"scalars":[],"collections":[{"path":"$.n.m","keys":` + str + `,"elements":[{"path":"$.v","compare":"exact"}]}]}}`, "E_VALUE_TYPE", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			exit, code, object, _ := respond(t, c.req)
			if exit != c.exit || code != c.code {
				t.Fatalf("exit %d, code %q, object %q; want exit %d, code %q", exit, code, object, c.exit, c.code)
			}
		})
	}
	// a repeated key name is a verdict-level matter today (E_PLAN_INVALID only once an element needs the path): pin that both ways
	_, code, _, _ := respond(t, head+`"intent":`+list+`,"observed":`+list+`,`+obs+coll(`[{"name":"k","type":"string"},{"name":"k","type":"string"}]`, ``))
	if code != "E_PLAN_INVALID" {
		t.Fatalf("a repeated key name with an element: code %q", code)
	}
	// a bool or null scalar is read, and is not refused as a number
	exit, code, object, _ := respond(t, head+`"intent":{"n":true},"observed":{"n":true},"observation":[{"path":"$.n","coverage":"observed"}],"plan":{"scalars":[{"path":"$.n","compare":"exact"}],"collections":[]}}`)
	if exit != 0 || code != "" || object != "CONFORMANT" {
		t.Fatalf("a bool scalar: exit %d code %q object %q", exit, code, object)
	}
}

// failingWriter refuses every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("the pipe is closed") }

// A response that cannot be written is an internal failure (exit 4), not a success (r6 survivor: the write error could be ignored).
func TestAnUnwritableResponseIsAnInternalFailure(t *testing.T) {
	for name, req := range map[string]string{
		"protocol 1 verdict": `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[{"path":"a","coverage":"observed"}],"plan":{"scalars":[{"path":"a","compare":"exact"}],"collections":[]}}`,
		"protocol 2 verdict": `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{"a":1},"observed":{"a":1},"observation":[{"path":"$.a","coverage":"observed"}],"plan":{"scalars":[{"path":"$.a","compare":"exact"}],"collections":[]}}`,
		"a refusal":          `{`,
	} {
		if exit := Run(bytes.NewReader([]byte(req)), failingWriter{}, Options{}); exit != ExitInternal {
			t.Errorf("%s: exit %d with a failing writer; want %d", name, exit, ExitInternal)
		}
	}
}

// Protocol 1 collections (r6 survivors observable through the command): an element field with an undefined compare type is a plan
// that is not well formed, and an element that exists on the observed side only is still found when the intent has no list.
func TestProtocol1CollectionsAreObservable(t *testing.T) {
	exit, code, _, _ := respond(t, `{"protocol":1,"intent":{"l":[{"k":"a","f":1}]},"observed":{"l":[{"k":"a","f":1}]},"observation":[{"path":"l","coverage":"observed"}],`+
		`"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"path":"f","compare":"x"}]}]}}`)
	if exit != 3 || code != "E_PLAN_INVALID" {
		t.Errorf("an undefined element compare type: exit %d code %q", exit, code)
	}
	exit, code, object, fields := respond(t, `{"protocol":1,"intent":{},"observed":{"l":[{"k":"a","f":1}]},"observation":[{"path":"l","coverage":"observed"}],`+
		`"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"path":"f","compare":"exact"}]}]}}`)
	if exit != 0 || code != "" || object != "DRIFT" || fields["l"] != "DRIFT" || fields["l/{k=a}/f"] != "UNOBSERVED" {
		t.Errorf("an observed-only element: exit %d code %q object %q fields %v", exit, code, object, fields)
	}
}

// A key whose value is a list or an object has no identity in a path (r6 survivor: the object case could be dropped).
func TestProtocol1KeyValuesThatAreNotScalarsHaveNoIdentity(t *testing.T) {
	for name, key := range map[string]string{"object": `{"x":1}`, "list": `[1]`, "null": `null`} {
		exit, code, _, _ := respond(t, `{"protocol":1,"intent":{"l":[{"k":`+key+`,"f":1}]},"observed":{"l":[]},"observation":[],`+
			`"plan":{"scalars":[],"collections":[{"path":"l","topology":"map","keys":["k"],"elements":[{"path":"f","compare":"exact"}]}]}}`)
		if exit != 3 || code != "E_ELEMENT_IDENTITY" {
			t.Errorf("%s key: exit %d code %q", name, exit, code)
		}
	}
}
