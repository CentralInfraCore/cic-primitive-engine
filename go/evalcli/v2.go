package evalcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/pathtext"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
	"github.com/CentralInfraCore/cic-primitive-engine/go/verdict"
)

// ProtocolV2 is the protocol number of the cic-path/1 + cic-elemid/1 evaluation. It is the WP-3 draft of protocol 2: the request
// states its scheme names and profile, paths are canonical ADR 0006 texts, collection keys are typed. It does NOT yet carry the
// richer evidence of the Wire V2 proposal (capability, authored_absent, schema_default, expected_keys), which stays under review;
// when that is frozen it may take the next protocol number.
const ProtocolV2 = 2

// ProfilePoC is the numeric profile of the PoC (cic-poc-numeric/1): string, boolean and integer within plus or minus (2^53 - 1).
const ProfilePoC = "cic-poc-numeric/1"

// CodeNumericProfile: a number outside the profile, refused at the boundary on its original token.
const CodeNumericProfile = "E_NUMERIC_PROFILE"

// collectionWireV2 is a keyed list of the plan.
type collectionWireV2 struct {
	Path     string           `json:"path"`
	Keys     []elemid.KeySpec `json:"keys"`
	Elements []fieldPlanWire  `json:"elements"`
}

// requestWireV2 is the protocol 2 request document.
type requestWireV2 struct {
	Protocol       int                    `json:"protocol"`
	PathScheme     string                 `json:"path_scheme"`
	IdentityScheme string                 `json:"identity_scheme"`
	Profile        string                 `json:"profile"`
	Intent         map[string]interface{} `json:"intent"`
	Observed       map[string]interface{} `json:"observed"`
	Observation    []struct {
		Path     string `json:"path"`
		Coverage string `json:"coverage"`
	} `json:"observation"`
	Plan struct {
		Scalars     []fieldPlanWire    `json:"scalars"`
		Collections []collectionWireV2 `json:"collections"`
	} `json:"plan"`
}

// responseWireV2 is the protocol 2 response document.
type responseWireV2 struct {
	Protocol       int             `json:"protocol"`
	Engine         Identity        `json:"engine"`
	RequestDigest  string          `json:"request_digest"`
	PathScheme     string          `json:"path_scheme,omitempty"`
	IdentityScheme string          `json:"identity_scheme,omitempty"`
	Profile        string          `json:"profile,omitempty"`
	Verdict        json.RawMessage `json:"verdict,omitempty"`
	VerdictDigest  string          `json:"verdict_digest,omitempty"`
	Error          *errorWire      `json:"error,omitempty"`
}

// profileOK reports whether a decoded value holds only strings, booleans, null, lists, objects and integers in canonical
// spelling within plus or minus (2^53 - 1): the profile is checked on the ORIGINAL token (json.Number), before any conversion.
func profileOK(v interface{}) bool {
	switch t := v.(type) {
	case nil, bool, string:
		return true
	case json.Number:
		s := t.String()
		if s != "0" {
			d := strings.TrimPrefix(s, "-")
			if d == "" || d[0] < '1' || d[0] > '9' || strings.Trim(d, "0123456789") != "" {
				return false
			}
		}
		if len(s) > 20 { // canonical, so it has no leading zero: out of the profile, and not converted
			return false
		}
		n, ok := new(big.Int).SetString(s, 10)
		return ok && n.CmpAbs(big.NewInt(elemid.PoCLimit)) <= 0
	case []interface{}:
		for _, e := range t {
			if !profileOK(e) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		for _, e := range t {
			if !profileOK(e) {
				return false
			}
		}
		return true
	}
	return false
}

// runV2 evaluates one protocol 2 request.
func runV2(raw []byte, base responseWire, out ioWriter) int {
	resp := responseWireV2{Protocol: ProtocolV2, Engine: base.Engine, RequestDigest: base.RequestDigest}
	reject := func(code, msg, side string, exit int) int {
		resp.Error = &errorWire{Code: code, Message: msg, Side: side}
		return writeAny(out, resp, exit)
	}
	if err := checkShape(raw); err != nil {
		return reject(CodeRequestInvalid, err.Error(), "", ExitRejected)
	}
	var rq requestWireV2
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber() // a number stays exactly as written: the profile is checked on the token
	if err := dec.Decode(&rq); err != nil {
		return reject(CodeRequestInvalid, err.Error(), "", ExitRejected)
	}
	if dec.More() || dec.InputOffset() != int64(len(bytes.TrimRight(raw, " \t\r\n"))) {
		return reject(CodeRequestInvalid, "trailing data after the request document", "", ExitRejected)
	}
	if rq.PathScheme != plan.PathScheme || rq.IdentityScheme != elemid.Contract || rq.Profile != ProfilePoC {
		return reject(CodeProtocol, fmt.Sprintf("protocol 2 needs path_scheme %q, identity_scheme %q and profile %q", plan.PathScheme, elemid.Contract, ProfilePoC), "", ExitUsage)
	}
	if rq.Intent == nil || rq.Observed == nil {
		return reject(CodeRequestInvalid, "intent and observed are required", "", ExitRejected)
	}
	resp.PathScheme, resp.IdentityScheme, resp.Profile = rq.PathScheme, rq.IdentityScheme, rq.Profile
	if !profileOK(map[string]interface{}(rq.Intent)) {
		return reject(CodeNumericProfile, "a number in the intent is outside cic-poc-numeric/1", "intent", ExitRejected)
	}
	if !profileOK(map[string]interface{}(rq.Observed)) {
		return reject(CodeNumericProfile, "a number in the observed state is outside cic-poc-numeric/1", "observed", ExitRejected)
	}
	obs := conformance.NewObservation()
	entries := observationSet{}
	for _, o := range rq.Observation {
		if err := entries.add(obs, o.Path, o.Path, o.Coverage); err != nil {
			return reject(CodeRequestInvalid, err.Error(), "", ExitRejected)
		}
	}
	cp := plan.ConformancePlanV2{}
	for _, fp := range rq.Plan.Scalars {
		cp.Scalars = append(cp.Scalars, plan.FieldPlan{Path: fp.Path, Compare: conformance.CompareType(fp.Compare)})
	}
	for _, c := range rq.Plan.Collections {
		cv := plan.CollectionPlanV2{Path: c.Path, Keys: c.Keys}
		for _, fp := range c.Elements {
			cv.Elements = append(cv.Elements, plan.FieldPlan{Path: fp.Path, Compare: conformance.CompareType(fp.Compare)})
		}
		cp.Collections = append(cp.Collections, cv)
	}
	intent, err := materialize(rq.Intent, func(_ string, val interface{}) materialized.FieldEvidence {
		return materialized.NewIntentFieldEvidence(materialized.NewAuthoredIntentEvidence(val, true))
	})
	if err != nil {
		return reject(CodeRequestInvalid, err.Error(), "intent", ExitRejected)
	}
	// the object key a planned list or a nested planned scalar goes through; the path is read by its grammar, never cut as text
	listKeys := map[string]bool{}
	through := func(path string, list bool) {
		if segs, perr := pathtext.Parse(path); perr == nil && len(segs) > 0 && !segs[0].IsItem && (list || len(segs) > 1) {
			listKeys[segs[0].Field] = true
		}
	}
	for _, c := range rq.Plan.Collections {
		through(c.Path, true)
	}
	for _, fp := range rq.Plan.Scalars {
		through(fp.Path, false)
	}
	observed, err := materialize(rq.Observed, func(k string, val interface{}) materialized.FieldEvidence {
		// the value of a planned list stays readable whatever its coverage says, so that a wrong type cannot hide
		if listKeys[k] {
			return materialized.NewObservationFieldEvidence(conformance.CoverageObserved, val)
		}
		// the evidence of a key is the entry of its canonical path; a name with no canonical writing has none
		path, ferr := pathtext.Format([]pathtext.Seg{{Field: k}})
		if ferr != nil {
			return materialized.NewObservationFieldEvidence(conformance.CoverageUnobserved, val)
		}
		return materialized.NewObservationFieldEvidence(obs.Coverage(path), val)
	})
	if err != nil {
		return reject(CodeRequestInvalid, err.Error(), "observed", ExitRejected)
	}
	if r := cp.Validate(); r != nil {
		return reject(r.Code, r.Detail, r.Side, ExitRejected)
	}
	for _, o := range rq.Observation {
		if _, perr := pathtext.Parse(o.Path); perr != nil {
			return reject(CodeRequestInvalid, fmt.Sprintf("the observation entry %q is no cic-path/1 path", o.Path), "", ExitRejected)
		}
	}
	planned := map[string]string{}
	for _, fp := range cp.Scalars {
		if segs, perr := pathtext.Parse(fp.Path); perr == nil && len(segs) == 1 {
			planned[segs[0].Field] = fp.Path
		}
	}
	if path, found := absentButThere(rq.Observed, obs, planned); found {
		return reject(plan.CodeCoverageContradiction, path+" is covered absent and is there", "observed", ExitRejected)
	}
	v, refusal, err := verdict.EvaluateAndBuildV2(intent, observed, obs, cp, elemid.ProfilePoC)
	if err != nil {
		return reject(CodeInternal, err.Error(), "", ExitInternal)
	}
	if refusal != nil {
		return reject(refusal.Code, refusal.Detail, refusal.Side, ExitRejected)
	}
	canon, err := v.CanonicalBytes()
	if err != nil {
		return reject(CodeInternal, err.Error(), "", ExitInternal)
	}
	resp.Verdict = canon
	resp.VerdictDigest = digestOf(canon)
	return writeAny(out, resp, ExitOK)
}
