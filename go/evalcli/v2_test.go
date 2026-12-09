package evalcli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/pathtext"
)

type responseV2 struct {
	Protocol       int             `json:"protocol"`
	RequestDigest  string          `json:"request_digest"`
	PathScheme     string          `json:"path_scheme"`
	IdentityScheme string          `json:"identity_scheme"`
	Profile        string          `json:"profile"`
	Verdict        json.RawMessage `json:"verdict"`
	VerdictDigest  string          `json:"verdict_digest"`
	Error          *errorWire      `json:"error"`
}

func runV2Req(t *testing.T, req string) (responseV2, int) {
	t.Helper()
	var out bytes.Buffer
	code := Run(strings.NewReader(req), &out, Options{})
	var r responseV2
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("not a JSON response: %v: %q", err, out.String())
	}
	return r, code
}

// requestV2 builds a protocol 2 request for a keyed list "tags" with an element field "value", observing every element path.
func requestV2(t *testing.T, keys []elemid.KeySpec, intent, observed []interface{}) string {
	t.Helper()
	obs := []map[string]string{{"path": "$.tags", "coverage": "observed"}}
	seen := map[string]bool{}
	there := map[string]bool{}
	for _, id := range elemid.Identities(keys, observed, elemid.ProfilePoC).Identities {
		there[id] = true
	}
	for _, side := range [][]interface{}{intent, observed} {
		res := elemid.Identities(keys, side, elemid.ProfilePoC)
		for _, id := range res.Identities {
			segs, err := pathtext.Parse("$.tags" + id)
			if err != nil {
				t.Fatal(err)
			}
			p, _ := pathtext.Format(append(segs, pathtext.Seg{Field: "value"}))
			if !seen[p] {
				seen[p] = true
				coverage := "absent"
				if there[id] {
					coverage = "observed"
				}
				obs = append(obs, map[string]string{"path": p, "coverage": coverage})
			}
		}
	}
	req := map[string]interface{}{
		"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1",
		"intent": map[string]interface{}{"tags": intent}, "observed": map[string]interface{}{"tags": observed}, "observation": obs,
		"plan": map[string]interface{}{"scalars": []interface{}{}, "collections": []interface{}{map[string]interface{}{
			"path": "$.tags", "keys": keys, "elements": []interface{}{map[string]string{"path": "$.value", "compare": "exact"}}}}},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The seven asymmetric verdict-level pairs on the real protocol 2 command path (Run), under both orders of both lists.
func TestTheAsymmetricPairsOnTheProtocol2CLI(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/elemid/verdict-pairs.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var pairs []struct {
		ID     string           `json:"id"`
		Keys   []elemid.KeySpec `json:"keys"`
		Intent []interface{}    `json:"intent"`
		Obs    []interface{}    `json:"observed"`
		Expect struct {
			Refusal *struct{ Code, Side string } `json:"refusal"`
			NotConf bool                         `json:"not_conformant"`
		} `json:"protocol2_expect"`
	}
	if err := dec.Decode(&pairs); err != nil || len(pairs) != 7 {
		t.Fatalf("%v %d", err, len(pairs))
	}
	rev := func(l []interface{}) []interface{} {
		out := make([]interface{}, len(l))
		for i := range l {
			out[len(l)-1-i] = l[i]
		}
		return out
	}
	for _, p := range pairs {
		for _, in := range [][]interface{}{p.Intent, rev(p.Intent)} {
			for _, ob := range [][]interface{}{p.Obs, rev(p.Obs)} {
				r, code := runV2Req(t, requestV2(t, p.Keys, in, ob))
				switch {
				case p.Expect.Refusal != nil:
					if code != ExitRejected || r.Error == nil || r.Error.Code != p.Expect.Refusal.Code || r.Error.Side != p.Expect.Refusal.Side || r.Verdict != nil {
						t.Errorf("%s: exit %d %+v, want refusal %+v", p.ID, code, r.Error, p.Expect.Refusal)
					}
				case p.Expect.NotConf:
					var v struct{ Object string }
					_ = json.Unmarshal(r.Verdict, &v)
					if code != ExitOK || v.Object == "CONFORMANT" || v.Object == "" {
						t.Errorf("%s: exit %d %s, want a verdict that is not CONFORMANT", p.ID, code, v.Object)
					}
				}
			}
		}
	}
}

// A conformant keyed list: a verdict v2 that names its scheme, binds the request, and uses ADR 0006 paths.
func TestAConformantKeyedListGivesAVerdictV2(t *testing.T) {
	keys := []elemid.KeySpec{{Name: "key", Type: "string"}}
	l := []interface{}{map[string]interface{}{"key": "env", "value": "prod"}, map[string]interface{}{"key": "owner", "value": "net"}}
	req := requestV2(t, keys, l, []interface{}{l[1], l[0]})
	r, code := runV2Req(t, req)
	if code != ExitOK || r.Error != nil {
		t.Fatalf("exit %d %+v", code, r.Error)
	}
	if r.Protocol != 2 || r.PathScheme != "cic-path/1" || r.IdentityScheme != "cic-elemid/1" || r.Profile != "cic-poc-numeric/1" {
		t.Errorf("response identity %+v", r)
	}
	var v struct {
		Version  int               `json:"verdict_schema_version"`
		Scheme   string            `json:"path_scheme"`
		Identity string            `json:"identity_scheme"`
		Profile  string            `json:"numeric_profile"`
		Object   string            `json:"object"`
		Fields   map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(r.Verdict, &v); err != nil {
		t.Fatal(err)
	}
	if v.Identity != "cic-elemid/1" || v.Profile != "cic-poc-numeric/1" {
		t.Errorf("the verdict does not carry its identity scheme and numeric profile: %+v", v)
	}
	if v.Version != 4 || v.Scheme != "cic-path/1" || v.Object != "CONFORMANT" || v.Fields[`$.tags[{key="env"}].value`] != "CONFORMANT" || len(v.Fields) != 2 {
		t.Errorf("verdict %+v", v)
	}
	if r.RequestDigest != digestOf([]byte(req)) || r.VerdictDigest != digestOf(r.Verdict) {
		t.Error("digests do not bind the bytes")
	}
	// the same request again, byte for byte the same response
	var a, b bytes.Buffer
	Run(strings.NewReader(req), &a, Options{})
	Run(strings.NewReader(req), &b, Options{})
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("protocol 2 is not deterministic")
	}
}

// Requests the protocol 2 boundary refuses, with the code and the side.
func TestProtocol2Refusals(t *testing.T) {
	keys := []elemid.KeySpec{{Name: "key", Type: "string"}}
	l := []interface{}{map[string]interface{}{"key": "env", "value": "prod"}}
	good := requestV2(t, keys, l, l)
	mut := func(from, to string) string { return strings.Replace(good, from, to, 1) }
	cases := []struct {
		name, req, code, side string
		exit                  int
	}{
		{"unknown path scheme", mut(`"cic-path/1"`, `"engine-path/0"`), CodeProtocol, "", ExitUsage},
		{"unknown identity scheme", mut(`"cic-elemid/1"`, `"engine-elemkey/0"`), CodeProtocol, "", ExitUsage},
		{"unknown profile", mut(`"cic-poc-numeric/1"`, `"cic-poc-numeric/2"`), CodeProtocol, "", ExitUsage},
		{"a v1-shaped body under protocol 2", `{"protocol":2,"intent":{},"observed":{},"observation":[],"plan":{"scalars":[],"collections":[{"path":"/tags","topology":"map","keys":["key"],"elements":[]}]}}`, CodeRequestInvalid, "", ExitRejected},
		{"legacy slash path", strings.ReplaceAll(good, `"$.tags"`, `"/tags"`), "E_PLAN_INVALID", "", ExitRejected},
		{"a key declared with a type that has no encoding", mut(`"type":"string"`, `"type":"boolean"`), "E_PLAN_INVALID", "", ExitRejected},
		{"a number outside the profile in the intent", mut(`"value":"prod"}]`, `"value":"prod","n":9007199254740992}]`), CodeNumericProfile, "intent", ExitRejected},
		{"a decimal in the observed state", strings.Replace(good, `"observed":{"tags":[{"key":"env","value":"prod"}]}`, `"observed":{"tags":[{"key":"env","value":"prod","x":1.0}]}`, 1), CodeNumericProfile, "observed", ExitRejected},
		{"an exponent in the intent", strings.Replace(good, `"intent":{"tags":[{"key":"env","value":"prod"}]}`, `"intent":{"tags":[{"key":"env","value":"prod","x":1e2}]}`, 1), CodeNumericProfile, "intent", ExitRejected},
	}
	for _, c := range cases {
		r, code := runV2Req(t, c.req)
		if code != c.exit || r.Error == nil || r.Error.Code != c.code || r.Error.Side != c.side || r.Verdict != nil {
			t.Errorf("%s: exit %d error %+v, want exit %d %s side %q", c.name, code, r.Error, c.exit, c.code, c.side)
		}
	}
	// the boundary values of the profile are accepted
	for _, ok := range []string{"9007199254740991", "-9007199254740991", "0"} {
		req := strings.Replace(good, `"intent":{"tags":[{"key":"env","value":"prod"}]}`, `"intent":{"tags":[{"key":"env","value":"prod","n":`+ok+`}]}`, 1)
		if r, code := runV2Req(t, req); code != ExitOK {
			t.Errorf("profile boundary %s refused: %+v", ok, r.Error)
		}
	}
}

// The legacy protocol 1 is untouched by the existence of protocol 2: the same request still gives the same legacy response.
func TestProtocol1StaysLegacy(t *testing.T) {
	v := vectors(t)[0]
	r, code, _ := run(t, v.request, Options{})
	if code != ExitOK || r.Protocol != 1 || string(r.Verdict) != v.expected.Canonical {
		t.Fatalf("protocol 1 changed: exit %d %+v", code, r.Protocol)
	}
}

// The request is read strictly: the same bytes mean one thing (member names are case-exact, a repeated member and an undeclared member
// are refused, every declared member is required); this is also what the Rust command does, so the two read a request alike.
func TestProtocol2RequestIsReadStrictly(t *testing.T) {
	keys := []elemid.KeySpec{{Name: "key", Type: "string"}}
	l := []interface{}{map[string]interface{}{"key": "env", "value": "prod"}}
	good := requestV2(t, keys, l, l)
	cases := map[string]string{
		"a member in another case":                           strings.Replace(good, `"keys":[{"name"`, `"Keys":[{"name"`, 1),
		"a key declaration in another case":                  strings.Replace(good, `"name":"key"`, `"Name":"key"`, 1),
		"a repeated member":                                  strings.Replace(good, `"protocol":2}`, `"protocol":2,"protocol":2}`, 1),
		"a repeated nested member":                           strings.Replace(good, `"name":"key"`, `"name":"key","name":"key"`, 1),
		"an undeclared member":                               strings.Replace(good, `"protocol":2}`, `"protocol":2,"extra":1}`, 1),
		"a missing observation":                              strings.Replace(good, `"observation":`, `"observations":`, 1),
		"no schemes (a missing member is not a wrong value)": `{"protocol":2,"intent":{},"observed":{},"observation":[],"plan":{"scalars":[],"collections":[]}}`,
		"a missing plan member":                              strings.Replace(good, `,"scalars":[]`, ``, 1),
	}
	for name, req := range cases {
		if req == good {
			t.Errorf("%s: the case did not change the request (the replacement matched nothing)", name)
			continue
		}
		r, code := runV2Req(t, req)
		if code != ExitRejected || r.Error == nil || r.Error.Code != CodeRequestInvalid || r.Verdict != nil {
			t.Errorf("%s: exit %d %+v", name, code, r.Error)
		}
	}
	if _, code := runV2Req(t, good); code != ExitOK {
		t.Fatalf("the good request was refused: %d", code)
	}
}

// A request that names another protocol number never yields a verdict and never falls back to an evaluation under a protocol the request
// did not name. The Go program speaks protocols 1 and 2, so a protocol 3 request and a protocol 1 request with a protocol 2 body reach
// the legacy reader and are refused there (E_REQUEST_INVALID, exit 3); the Rust command, which speaks protocol 2 only, answers
// E_PROTOCOL (exit 2) for the same bytes. Both refuse; the codes differ by design and are pinned on each side.
func TestAnotherProtocolNumberIsRefusedWithoutAVerdict(t *testing.T) {
	keys := []elemid.KeySpec{{Name: "key", Type: "string"}}
	l := []interface{}{map[string]interface{}{"key": "env", "value": "prod"}}
	good := requestV2(t, keys, l, l)
	for name, req := range map[string]string{
		"protocol 3":                        strings.Replace(good, `"protocol":2}`, `"protocol":3}`, 1),
		"protocol 1 with a protocol 2 body": strings.Replace(good, `"protocol":2}`, `"protocol":1}`, 1),
	} {
		if req == good {
			t.Errorf("%s: the case did not change the request", name)
			continue
		}
		r, code := runV2Req(t, req)
		if code != ExitRejected || r.Error == nil || r.Error.Code != CodeRequestInvalid || r.Verdict != nil {
			t.Errorf("%s: exit %d error %+v, want exit %d %s and no verdict", name, code, r.Error, ExitRejected, CodeRequestInvalid)
		}
	}
}
