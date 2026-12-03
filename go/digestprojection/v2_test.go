package digestprojection

import (
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
)

// The scheme names, the profile, the key order and the key types are inside the digested plan bytes.
func TestPlanDigestV2BindsSchemeProfileAndKeys(t *testing.T) {
	cp := plan.ConformancePlanV2{Collections: []plan.CollectionPlanV2{{Path: "$.tags", Keys: []elemid.KeySpec{{Name: "a", Type: "string"}, {Name: "b", Type: "string"}},
		Elements: []plan.FieldPlan{{Path: "$.value", Compare: conformance.CompareExact}}}}}
	base, err := ConformancePlanDigestV2(cp, elemid.ProfileIDPoC)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := ConformancePlanDigestV2(cp, "cic-poc-numeric/2")
	if base == other {
		t.Error("the plan digest does not depend on the numeric profile")
	}
	swapped := cp
	swapped.Collections = []plan.CollectionPlanV2{{Path: "$.tags", Keys: []elemid.KeySpec{{Name: "b", Type: "string"}, {Name: "a", Type: "string"}}, Elements: cp.Collections[0].Elements}}
	if d, _ := ConformancePlanDigestV2(swapped, elemid.ProfileIDPoC); d == base {
		t.Error("the declared key order is not in the plan digest")
	}
	typed := cp
	typed.Collections = []plan.CollectionPlanV2{{Path: "$.tags", Keys: []elemid.KeySpec{{Name: "a", Type: "integer"}, {Name: "b", Type: "string"}}, Elements: cp.Collections[0].Elements}}
	if d, _ := ConformancePlanDigestV2(typed, elemid.ProfileIDPoC); d == base {
		t.Error("the key type is not in the plan digest")
	}
	proj := PlanDigestProjectionV2(cp, elemid.ProfileIDPoC)
	if proj["path_scheme"] != plan.PathScheme || proj["identity_scheme"] != plan.IdentityScheme || proj["numeric_profile"] != elemid.ProfileIDPoC {
		t.Errorf("projection: %v", proj)
	}
	// a plan of the legacy form has another digest by construction (different projection keys)
	legacy, _ := ConformancePlanDigest(plan.ConformancePlan{})
	if legacy == base {
		t.Error("legacy and v2 plan digests coincide")
	}
}
