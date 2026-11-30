package verdict

import (
	"fmt"
	"sort"

	"github.com/CentralInfraCore/cic-primitive-engine/go/canonical"
	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/digestprojection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
)

// SchemaVersionV2 is the verdict document version of protocol 2: the paths of its fields are cic-path/1 texts and it names its
// path scheme. It is a separate verdict contract; the verdict_schema_version 1 artifact (Verdict) is unchanged.
const SchemaVersionV2 = 2

// VerdictV2 is the protocol 2 verdict artifact: the five members of Verdict plus the three identifiers that give its paths and
// numbers their meaning (path scheme, element identity scheme, numeric profile), so that they sit inside the digested bytes.
type VerdictV2 struct {
	SchemaVersion         int64
	PathScheme            string
	IdentityScheme        string
	NumericProfile        string
	Object                plan.ObjectConformance
	Fields                map[string]conformance.FieldVerdict
	ConformancePlanDigest string
	ObservationDigest     string
}

// EvaluateAndBuildV2 evaluates under the protocol 2 plan and builds the verdict in one operation, so the plan digest is that of
// the plan that was executed. A refusal (a malformed plan or request) yields no verdict.
func EvaluateAndBuildV2(
	intent, observed materialized.MaterializedObject,
	obs *conformance.Observation,
	cp plan.ConformancePlanV2,
	profile elemid.Profile,
) (VerdictV2, *plan.Refusal, error) {
	profileID := elemid.ProfileIDPoC
	if profile != elemid.ProfilePoC {
		return VerdictV2{}, &plan.Refusal{Code: plan.CodePlanInvalid, Detail: "protocol 2 evaluates under the PoC numeric profile only"}, nil
	}
	result, refusal := plan.EvaluateV2(intent, observed, obs, cp, profile)
	if refusal != nil {
		return VerdictV2{}, refusal, nil
	}
	if len(result.Fields) != len(result.Consumed) {
		return VerdictV2{}, nil, inconsistent("$", "classified paths and consumed evidence differ")
	}
	for _, p := range sortedPaths(result.Fields) {
		if _, ok := result.Consumed[p]; !ok {
			return VerdictV2{}, nil, inconsistent(p, "classified path has no consumed observation evidence")
		}
	}
	if want := plan.Aggregate(result.Fields); want != result.Object {
		return VerdictV2{}, nil, inconsistent("$", fmt.Sprintf("object %s does not follow from fields (expected %s)", result.Object, want))
	}
	planDigest, err := digestprojection.ConformancePlanDigestV2(cp, profileID)
	if err != nil {
		return VerdictV2{}, nil, err
	}
	obsDigest, err := digestprojection.ObservationDigest(result.Consumed)
	if err != nil {
		return VerdictV2{}, nil, err
	}
	fields := make(map[string]conformance.FieldVerdict, len(result.Fields))
	for k, v := range result.Fields {
		fields[k] = v
	}
	return VerdictV2{SchemaVersion: SchemaVersionV2, PathScheme: plan.PathScheme, IdentityScheme: plan.IdentityScheme, NumericProfile: profileID, Object: result.Object, Fields: fields,
		ConformancePlanDigest: planDigest, ObservationDigest: obsDigest}, nil, nil
}

// Value is the artifact as a value tree: exactly eight keys.
func (v VerdictV2) Value() map[string]interface{} {
	paths := make([]string, 0, len(v.Fields))
	for p := range v.Fields {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	fields := make(map[string]interface{}, len(v.Fields))
	for _, p := range paths {
		fields[p] = string(v.Fields[p])
	}
	return map[string]interface{}{
		"verdict_schema_version":  v.SchemaVersion,
		"path_scheme":             v.PathScheme,
		"identity_scheme":         v.IdentityScheme,
		"numeric_profile":         v.NumericProfile,
		"object":                  string(v.Object),
		"fields":                  fields,
		"conformance_plan_digest": v.ConformancePlanDigest,
		"observation_digest":      v.ObservationDigest,
	}
}

// CanonicalBytes is the artifact's canonical bytes (section A).
func (v VerdictV2) CanonicalBytes() ([]byte, error) {
	return canonical.ToCanonicalJSON(v.Value())
}
