package evalcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const corpus = "../../conformance/differential/verdict"

type vector struct {
	name     string
	request  []byte
	expected struct {
		Canonical string `json:"canonical"`
	}
}

// vectors loads every untampered differential verdict vector and turns its input into a protocol request.
func vectors(t *testing.T) []vector {
	t.Helper()
	entries, err := os.ReadDir(corpus)
	if err != nil {
		t.Fatal(err)
	}
	var out []vector
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(corpus, e.Name(), "input.json"))
		if err != nil {
			t.Fatal(err)
		}
		var in map[string]json.RawMessage
		if err := json.Unmarshal(raw, &in); err != nil {
			t.Fatal(err)
		}
		if _, tampered := in["tamper"]; tampered {
			continue // a tamper op edits an evaluation result in-process; a request cannot carry one
		}
		in["protocol"] = json.RawMessage("1")
		req, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		v := vector{name: e.Name(), request: req}
		exp, err := os.ReadFile(filepath.Join(corpus, e.Name(), "expected.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(exp, &v.expected); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	if len(out) < 16 {
		t.Fatalf("only %d untampered vectors: an empty corpus trivially passes", len(out))
	}
	return out
}

type response struct {
	Protocol      int             `json:"protocol"`
	Engine        Identity        `json:"engine"`
	RequestDigest string          `json:"request_digest"`
	Verdict       json.RawMessage `json:"verdict"`
	VerdictDigest string          `json:"verdict_digest"`
	Error         *errorWire      `json:"error"`
}

func run(t *testing.T, req []byte, opts Options) (response, int, []byte) {
	t.Helper()
	var out bytes.Buffer
	code := Run(bytes.NewReader(req), &out, opts)
	var r response
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("the response is not a JSON document: %v: %q", err, out.String())
	}
	return r, code, out.Bytes()
}

// Every untampered differential vector, sent through the process boundary, yields exactly the verdict the engine's own vectors pin,
// bound to the request bytes by digest.
func TestEveryDifferentialVectorThroughTheBoundary(t *testing.T) {
	for _, v := range vectors(t) {
		r, code, _ := run(t, v.request, Options{})
		if code != ExitOK || r.Error != nil {
			t.Fatalf("%s: exit %d error %+v", v.name, code, r.Error)
		}
		if string(r.Verdict) != v.expected.Canonical {
			t.Errorf("%s: verdict differs from the pinned canonical bytes\n got %s\nwant %s", v.name, r.Verdict, v.expected.Canonical)
		}
		if r.RequestDigest != digestOf(v.request) || r.VerdictDigest != digestOf(r.Verdict) {
			t.Errorf("%s: digests do not bind the bytes", v.name)
		}
		if r.Protocol != Protocol || r.Engine.Name != "cic-primitive-eval" {
			t.Errorf("%s: identity %+v", v.name, r)
		}
	}
}

func TestTheResponseIsDeterministic(t *testing.T) {
	v := vectors(t)[0]
	_, _, a := run(t, v.request, Options{})
	_, _, b := run(t, v.request, Options{})
	if !bytes.Equal(a, b) {
		t.Fatal("the same request gave two different responses")
	}
}

// the bytes of the request, not its meaning, are what the digest binds: a respelled but equivalent request has another digest
func TestTheRequestDigestBindsTheExactBytes(t *testing.T) {
	v := vectors(t)[0]
	a, _, _ := run(t, v.request, Options{})
	spaced := append([]byte(" "), v.request...)
	b, _, _ := run(t, spaced, Options{})
	if a.RequestDigest == b.RequestDigest {
		t.Fatal("two spellings of a request share a digest")
	}
	if string(a.Verdict) != string(b.Verdict) {
		t.Fatal("the same meaning gave another verdict")
	}
}

func TestRejections(t *testing.T) {
	good := string(vectors(t)[0].request)
	cases := []struct {
		name, req string
		opts      Options
		code      string
		exit      int
	}{
		{"not json", `nope`, Options{}, CodeRequestInvalid, ExitRejected},
		{"empty", ``, Options{}, CodeRequestInvalid, ExitRejected},
		{"unknown field", strings.Replace(good, `"protocol":1`, `"protocol":1,"extra":1`, 1), Options{}, CodeRequestInvalid, ExitRejected},
		{"trailing document", good + good, Options{}, CodeRequestInvalid, ExitRejected},
		{"trailing garbage", good + ` x`, Options{}, CodeRequestInvalid, ExitRejected},
		{"other protocol", strings.Replace(good, `"protocol":1`, `"protocol":3`, 1), Options{}, CodeProtocol, ExitUsage},
		{"no protocol", strings.Replace(good, `,"protocol":1`, ``, 1), Options{}, CodeRequestInvalid, ExitRejected},
		{"null protocol", strings.Replace(good, `"protocol":1`, `"protocol":null`, 1), Options{}, CodeRequestInvalid, ExitRejected},
		{"intent missing", `{"protocol":1,"observed":{},"observation":[],"plan":{"scalars":[],"collections":[]}}`, Options{}, CodeRequestInvalid, ExitRejected},
		{"too large", good, Options{MaxRequestBytes: 10}, CodeRequestTooLarge, ExitRejected},
		{"malformed plan", `{"protocol":1,"intent":{"a":1},"observed":{"a":1},"observation":[{"path":"/a","coverage":"observed"}],"plan":{"scalars":[{"path":"/a","compare":"bogus"}],"collections":[]}}`, Options{}, CodePlanInvalid, ExitRejected},
	}
	for _, c := range cases {
		r, code, _ := run(t, []byte(c.req), c.opts)
		if code != c.exit || r.Error == nil || r.Error.Code != c.code {
			t.Errorf("%s: exit %d error %+v, want exit %d %s", c.name, code, r.Error, c.exit, c.code)
		}
		if r.Verdict != nil || r.VerdictDigest != "" {
			t.Errorf("%s: a rejection must not carry a verdict", c.name)
		}
	}
}

func TestARequestAtTheLimitIsAccepted(t *testing.T) {
	v := vectors(t)[0]
	_, code, _ := run(t, v.request, Options{MaxRequestBytes: int64(len(v.request))})
	if code != ExitOK {
		t.Fatalf("a request of exactly the limit was refused: exit %d", code)
	}
	_, code, _ = run(t, v.request, Options{MaxRequestBytes: int64(len(v.request)) - 1})
	if code != ExitRejected {
		t.Fatalf("a request one byte over the limit was accepted: exit %d", code)
	}
}

// the verdict reaches the caller byte for byte even when it contains characters the default JSON encoder would rewrite: the
// embedded bytes are exactly the engine's own canonical bytes (which themselves spell & < > as \u escapes)
func TestTheVerdictIsNotReEscaped(t *testing.T) {
	req := []byte(`{"protocol":1,"intent":{"a&b<c>":1},"observed":{"a&b<c>":1},"observation":[{"path":"/a&b<c>","coverage":"observed"}],"plan":{"scalars":[{"path":"/a&b<c>","compare":"exact"}],"collections":[]}}`)
	r, code, _ := run(t, req, Options{})
	if code != ExitOK {
		t.Fatalf("exit %d error %+v", code, r.Error)
	}
	var rq requestWire
	if err := json.Unmarshal(req, &rq); err != nil {
		t.Fatal(err)
	}
	v, err := evaluate(&rq)
	if err != nil {
		t.Fatal(err)
	}
	want, err := v.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(r.Verdict, want) {
		t.Fatalf("the embedded verdict differs from the canonical bytes\n got %s\nwant %s", r.Verdict, want)
	}
	if r.VerdictDigest != digestOf(want) {
		t.Fatal("the verdict digest does not cover the canonical bytes")
	}
}

// write must not rewrite the embedded verdict, whatever bytes it holds (the default encoder would turn < > & and U+2028 into escapes)
func TestWriteKeepsEmbeddedBytesVerbatim(t *testing.T) {
	var out bytes.Buffer
	embedded := "{\"a\":\"<&> \"}"
	write(&out, responseWire{Protocol: Protocol, Verdict: json.RawMessage(embedded)}, ExitOK)
	if !strings.Contains(out.String(), embedded) {
		t.Fatalf("the embedded bytes were rewritten: %q", out.String())
	}
}

// numbers are carried exactly: integers beyond 2^53 that differ must not compare equal
func TestNumbersAreNotRoundedThroughFloat64(t *testing.T) {
	req := func(intent, observed string) []byte {
		return []byte(`{"protocol":1,"intent":{"a":` + intent + `},"observed":{"a":` + observed + `},"observation":[{"path":"/a","coverage":"observed"}],"plan":{"scalars":[{"path":"/a","compare":"exact"}],"collections":[]}}`)
	}
	for _, c := range []struct{ intent, observed, want string }{
		{"9007199254740992", "9007199254740993", "DRIFT"},
		{"9007199254740993", "9007199254740993", "CONFORMANT"},
		{"12345678901234567890", "12345678901234567891", "DRIFT"},
		{"1", "2", "DRIFT"},
	} {
		r, code, _ := run(t, req(c.intent, c.observed), Options{})
		if code != ExitOK {
			t.Fatalf("%s vs %s: exit %d %+v", c.intent, c.observed, code, r.Error)
		}
		var v struct {
			Fields map[string]string `json:"fields"`
		}
		if err := json.Unmarshal(r.Verdict, &v); err != nil {
			t.Fatal(err)
		}
		if v.Fields["/a"] != c.want {
			t.Errorf("%s vs %s: %s, want %s", c.intent, c.observed, v.Fields["/a"], c.want)
		}
	}
}
