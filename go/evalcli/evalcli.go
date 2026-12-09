// Package evalcli is the process boundary of the Go evaluator: a thin adapter that reads one request, calls the existing
// verdict.EvaluateAndBuild and writes one response. It adds NO semantics of its own: every comparison, coverage rule and verdict
// comes from go/plan, go/conformance, go/materialized and go/verdict, so there is no second implementation behind the command line.
//
// # Protocol cic-engine-eval/1
//
// The request is one JSON document on standard input, in the wire form of the differential verdict vectors
// (conformance/differential/verdict/*/input.json) plus a protocol number:
//
//	{"protocol":1,"intent":{…},"observed":{…},"observation":[{"path":…,"coverage":…}],"plan":{"scalars":[…],"collections":[…]}}
//
// The response is one JSON document on standard output. Success:
//
//	{"protocol":1,"engine":{"name":…,"version":…,"source":…},"request_digest":"sha256:…","verdict":<canonical verdict>,
//	 "verdict_digest":"sha256:…"}
//
// request_digest is the digest of the exact request bytes, verdict_digest the digest of the verdict's canonical bytes, which are
// embedded unchanged, so a caller binds the verdict to the input it sent and re-derives both without trusting this program.
// Rejection:
//
//	{"protocol":1,"engine":{…},"request_digest":"sha256:…","error":{"code":…,"message":…}}
//
// Exit codes: 0 a verdict was written (a DRIFT verdict is still 0); 2 usage or protocol mismatch; 3 the request was rejected; 4 an
// internal failure. The request is bounded (Options.MaxRequestBytes); the program has no network, file or environment input.
package evalcli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
	"github.com/CentralInfraCore/cic-primitive-engine/go/verdict"
)

// Protocol is the wire protocol number this program speaks.
const Protocol = 1

// DefaultMaxRequestBytes bounds the request when the caller names no other limit.
const DefaultMaxRequestBytes = 4 << 20

// Exit codes of the command.
const (
	// ExitOK: a verdict was written.
	ExitOK = 0
	// ExitUsage: a usage error or a protocol mismatch.
	ExitUsage = 2
	// ExitRejected: the request was rejected.
	ExitRejected = 3
	// ExitInternal: an internal failure.
	ExitInternal = 4
)

// Rejection codes of this adapter (the engine's own codes, such as E_INCONSISTENT_VERDICT, pass through unchanged).
const (
	// CodeProtocol: the request names another protocol number.
	CodeProtocol = "E_PROTOCOL"
	// CodeRequestTooLarge: the request exceeds the limit.
	CodeRequestTooLarge = "E_REQUEST_TOO_LARGE"
	// CodeRequestInvalid: the request is not the documented document.
	CodeRequestInvalid = "E_REQUEST_INVALID"
	// CodePlanInvalid: the plan is malformed.
	CodePlanInvalid = "E_PLAN_INVALID"
	// CodeInternal: the evaluator failed unexpectedly.
	CodeInternal = "E_INTERNAL"
)

// Options configure one run.
type Options struct {
	// MaxRequestBytes bounds the request; 0 means DefaultMaxRequestBytes.
	MaxRequestBytes int64
}

// Identity names this program in every response.
type Identity struct {
	// Name is the program name.
	Name string `json:"name"`
	// Version is EvaluatorVersion.
	Version string `json:"version"`
	// Source is the VCS revision the binary was built from ("unknown" if the build carries none).
	Source string `json:"source"`
}

// EvaluatorVersion is the version of the evaluator both programs report. It changes when the same request can get another
// answer (docs/EVAL-CLI.md, section "Versions"); the Rust command states the same value.
const EvaluatorVersion = "0.3.0"

// Self is the identity of this program.
func Self() Identity {
	src := "unknown"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				src = s.Value
			}
		}
	}
	return Identity{Name: "cic-primitive-eval", Version: EvaluatorVersion, Source: src}
}

// fieldPlanWire is one planned path and how it is compared.
type fieldPlanWire struct {
	Path    string `json:"path"`
	Compare string `json:"compare"`
}

// requestWire is the request document.
type requestWire struct {
	Protocol    int                    `json:"protocol"`
	Intent      map[string]interface{} `json:"intent"`
	Observed    map[string]interface{} `json:"observed"`
	Observation []struct {
		Path     string `json:"path"`
		Coverage string `json:"coverage"`
	} `json:"observation"`
	Plan struct {
		Scalars     []fieldPlanWire `json:"scalars"`
		Collections []struct {
			Path     string          `json:"path"`
			Topology string          `json:"topology"`
			Keys     []string        `json:"keys"`
			Elements []fieldPlanWire `json:"elements"`
		} `json:"collections"`
	} `json:"plan"`
}

// responseWire is the response document.
type responseWire struct {
	Protocol      int             `json:"protocol"`
	Engine        Identity        `json:"engine"`
	RequestDigest string          `json:"request_digest,omitempty"`
	Verdict       json.RawMessage `json:"verdict,omitempty"`
	VerdictDigest string          `json:"verdict_digest,omitempty"`
	Error         *errorWire      `json:"error,omitempty"`
}

// errorWire is the rejection carried by a response.
type errorWire struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Side names the list ("intent" or "observed") a protocol 2 refusal is about; absent in protocol 1.
	Side string `json:"side,omitempty"`
}

// digestOf is the sha256:<hex> of bytes.
func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// materialize wraps a wire object into a MaterializedObject whose key set is its own: every field authored (intent) or carrying
// the coverage the observation names (observed), exactly as the differential vectors do.
func materialize(v map[string]interface{}, evidenceOf func(key string, val interface{}) materialized.FieldEvidence) (materialized.MaterializedObject, error) {
	fields := make(map[string]materialized.MaterializedField, len(v))
	keys := make(map[string]struct{}, len(v))
	for k, val := range v {
		keys[k] = struct{}{}
		fields[k] = materialized.MaterializedField{Capability: materialized.CapabilityImplemented, Evidence: evidenceOf(k, val)}
	}
	return materialized.NewMaterializedObject(fields, keys)
}

// observationSet holds the paths an observation list has named, to refuse a second entry of one path.
type observationSet map[string]bool

// add records one entry: the coverage has to be one of the four, and the path (identity is the one form of it) named once.
func (s observationSet) add(obs *conformance.Observation, identity, path, coverage string) error {
	c := conformance.Coverage(coverage)
	if !c.Valid() {
		return fmt.Errorf("unknown coverage %q", coverage)
	}
	if s[identity] {
		return fmt.Errorf("the observation names the path %q twice", path)
	}
	s[identity] = true
	obs.Set(path, c)
	return nil
}

// build turns a decoded request into the inputs of verdict.EvaluateAndBuild.
func build(rq *requestWire) (plan.ConformancePlan, materialized.MaterializedObject, materialized.MaterializedObject, *conformance.Observation, error) {
	obs := conformance.NewObservation()
	entries := observationSet{}
	for _, o := range rq.Observation {
		if !plan.LegacyObservationPath(o.Path) {
			return plan.ConformancePlan{}, materialized.MaterializedObject{}, materialized.MaterializedObject{}, nil, fmt.Errorf("the observation entry %q names no path", o.Path)
		}
		// every spelling of one path is one entry
		if err := entries.add(obs, plan.LegacyName(o.Path), plan.LegacyName(o.Path), o.Coverage); err != nil {
			return plan.ConformancePlan{}, materialized.MaterializedObject{}, materialized.MaterializedObject{}, nil, err
		}
	}
	toPlan := func(fp fieldPlanWire) plan.FieldPlan {
		return plan.FieldPlan{Path: fp.Path, Compare: conformance.CompareType(fp.Compare)}
	}
	scalars := make([]plan.FieldPlan, len(rq.Plan.Scalars))
	for i, fp := range rq.Plan.Scalars {
		scalars[i] = toPlan(fp)
	}
	collections := make([]plan.CollectionPlan, len(rq.Plan.Collections))
	for i, c := range rq.Plan.Collections {
		els := make([]plan.FieldPlan, len(c.Elements))
		for j, fp := range c.Elements {
			els[j] = toPlan(fp)
		}
		collections[i] = plan.CollectionPlan{Path: c.Path,
			Collection: collection.Collection{Topology: collection.CollectionTopology(c.Topology), Keys: c.Keys}, Elements: els}
	}
	intent, err := materialize(rq.Intent, func(_ string, val interface{}) materialized.FieldEvidence {
		return materialized.NewIntentFieldEvidence(materialized.NewAuthoredIntentEvidence(val, true))
	})
	if err != nil {
		return plan.ConformancePlan{}, materialized.MaterializedObject{}, materialized.MaterializedObject{}, nil, err
	}
	listKeys := map[string]bool{}
	for _, c := range rq.Plan.Collections {
		first, _, _ := strings.Cut(strings.Trim(c.Path, "/"), "/")
		listKeys[first] = true
	}
	for _, fp := range rq.Plan.Scalars {
		if first, _, nested := strings.Cut(strings.Trim(fp.Path, "/"), "/"); nested {
			listKeys[first] = true
		}
	}
	observed, err := materialize(rq.Observed, func(k string, val interface{}) materialized.FieldEvidence {
		// the value of a planned list stays readable whatever its coverage says, so that a wrong type cannot hide
		if listKeys[k] {
			return materialized.NewObservationFieldEvidence(conformance.CoverageObserved, val)
		}
		return materialized.NewObservationFieldEvidence(obs.Coverage(k), val)
	})
	return plan.ConformancePlan{Scalars: scalars, Collections: collections}, intent, observed, obs, err
}

// absentButThere names a planned top level field the observation calls absent while the request carries a value for it. Only
// the wire can show this: the materialized object holds no value under a coverage other than observed.
func absentButThere(observed map[string]interface{}, obs *conformance.Observation, planned map[string]string) (string, bool) {
	names := make([]string, 0, len(planned))
	for k := range planned {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if _, there := observed[k]; there && obs.Coverage(planned[k]) == conformance.CoverageAbsent {
			return planned[k], true
		}
	}
	return "", false
}

// evaluate runs the engine on a decoded request; a malformed plan panics inside the engine and is reported as a rejection.
func evaluate(rq *requestWire) (v verdict.Verdict, err error) {
	cp, intent, observed, obs, err := build(rq)
	if err != nil {
		return verdict.Verdict{}, rejection{CodeRequestInvalid, err.Error()}
	}
	defer func() {
		if r := recover(); r != nil {
			err = rejection{CodePlanInvalid, fmt.Sprint(r)}
		}
	}()
	cp.Validate()
	planned := map[string]string{}
	for _, fp := range cp.Scalars {
		if name := plan.LegacyName(fp.Path); !strings.Contains(name, "/") {
			planned[name] = name
		}
	}
	if path, found := absentButThere(rq.Observed, obs, planned); found {
		return verdict.Verdict{}, rejection{plan.CodeCoverageContradiction, path + " is covered absent and is there"}
	}
	v, err = verdict.EvaluateAndBuild(intent, observed, obs, cp)
	var refusal *plan.Refusal
	if errors.As(err, &refusal) {
		return verdict.Verdict{}, rejection{refusal.Code, refusal.Detail}
	}
	return v, err
}

// rejection is an error with a protocol code.
type rejection struct{ code, message string }

// Error renders the rejection.
func (r rejection) Error() string { return r.code + ": " + r.message }

// MaxNesting is the deepest container nesting a request document may have, counted from the root: the request object is level 1,
// a member object or array of it level 2, and so on. A deeper document is E_REQUEST_INVALID in both programs (docs/EVAL-CLI.md).
const MaxNesting = 256

// nestsTooDeep reports whether the document opens more than MaxNesting containers at once. It reads the bytes only (a string is
// skipped as a string), before any decoder sees them, so that the limit is the contract's and not a decoder's.
func nestsTooDeep(raw []byte) bool {
	depth, inString := 0, false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case inString:
			if c == '\\' {
				i++
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			depth++
			if depth > MaxNesting {
				return true
			}
		case c == '}' || c == ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

// Run reads one request from in, writes one response to out and returns the exit code.
func Run(in io.Reader, out io.Writer, opts Options) int {
	limit := opts.MaxRequestBytes
	if limit <= 0 {
		limit = DefaultMaxRequestBytes
	}
	raw, err := io.ReadAll(io.LimitReader(in, limit+1))
	resp := responseWire{Protocol: Protocol, Engine: Self(), RequestDigest: digestOf(raw)}
	reject := func(code, msg string, exit int) int {
		resp.Error = &errorWire{Code: code, Message: msg}
		return write(out, resp, exit)
	}
	switch {
	case err != nil:
		return reject(CodeInternal, "reading the request: "+err.Error(), ExitInternal)
	case int64(len(raw)) > limit:
		resp.RequestDigest = "" // the whole request was not read, so no digest can bind it
		return reject(CodeRequestTooLarge, fmt.Sprintf("the request exceeds %d bytes", limit), ExitRejected)
	}
	if err := validText(raw); err != nil {
		return reject(CodeRequestInvalid, err.Error(), ExitRejected)
	}
	if nestsTooDeep(raw) {
		return reject(CodeRequestInvalid, fmt.Sprintf("the request nests deeper than %d container levels", MaxNesting), ExitRejected)
	}
	var hdr struct {
		Protocol *int `json:"protocol"`
	}
	if json.Unmarshal(raw, &hdr) == nil {
		// a missing or null protocol member is a malformed request, not another protocol (docs/EVAL-CLI.md, as in the Rust command)
		if hdr.Protocol == nil {
			return reject(CodeRequestInvalid, "protocol is required", ExitRejected)
		}
		if *hdr.Protocol == ProtocolV2 {
			return runV2(raw, resp, out)
		}
	}
	var rq requestWire
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber() // a number stays exactly as written: a float64 would make 2^53 and 2^53+1 the same value
	if err := dec.Decode(&rq); err != nil {
		return reject(CodeRequestInvalid, err.Error(), ExitRejected)
	}
	if dec.More() || dec.InputOffset() != int64(len(bytes.TrimRight(raw, " \t\r\n"))) {
		return reject(CodeRequestInvalid, "trailing data after the request document", ExitRejected)
	}
	// the decoder keeps the last of a repeated member and matches names without case: either would drop a value unseen
	if err := unambiguous(raw, reflect.TypeOf(requestWire{})); err != nil {
		return reject(CodeRequestInvalid, err.Error(), ExitRejected)
	}
	if rq.Protocol != Protocol {
		return reject(CodeProtocol, fmt.Sprintf("the request speaks protocol %d, this program speaks %d", rq.Protocol, Protocol), ExitUsage)
	}
	if rq.Intent == nil || rq.Observed == nil {
		return reject(CodeRequestInvalid, "intent and observed are required", ExitRejected)
	}
	// numbers are checked on the request as sent, before anything is evaluated or dropped by its coverage
	for _, side := range []struct {
		name  string
		value map[string]interface{}
	}{{"intent", rq.Intent}, {"observed", rq.Observed}} {
		if at, why := collection.NumberFault(side.value); why != "" {
			return reject(CodeRequestInvalid, "the "+side.name+": "+at+" "+why, ExitRejected)
		}
	}
	v, err := evaluate(&rq)
	if err != nil {
		var rj rejection
		var ve *verdict.Error
		switch {
		case errors.As(err, &rj):
			return reject(rj.code, rj.message, ExitRejected)
		case errors.As(err, &ve):
			return reject(ve.Code, ve.Error(), ExitRejected)
		}
		return reject(CodeInternal, err.Error(), ExitInternal)
	}
	canon, err := v.CanonicalBytes()
	if err != nil {
		return reject(CodeInternal, err.Error(), ExitInternal)
	}
	resp.Verdict = canon
	resp.VerdictDigest = digestOf(canon)
	return write(out, resp, ExitOK)
}

// ioWriter is where a response is written.
type ioWriter = io.Writer

// write encodes the protocol 1 response document and returns the exit code.
func write(out io.Writer, resp responseWire, exit int) int {
	return writeAny(out, resp, exit)
}

// writeAny encodes a response document, keeping the embedded verdict bytes verbatim, and returns the exit code.
func writeAny(out io.Writer, resp interface{}, exit int) int {
	// the embedded canonical verdict must reach the caller byte for byte: the default encoder would rewrite <, > and & inside it
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		return ExitInternal
	}
	if _, err := out.Write(buf.Bytes()); err != nil {
		return ExitInternal
	}
	return exit
}
