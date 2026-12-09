package verdict

import (
	"math"
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/elemid"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
)

// A digest that cannot be computed is an error of the build, not a verdict with an empty digest (r6 survivors).
func TestADigestThatCannotBeComputedFailsTheBuild(t *testing.T) {
	cp, result := sample(t)
	result.Consumed["/shape"] = plan.NewObservedConsumedField(math.NaN())
	if v, err := Build(cp, result); err == nil {
		t.Fatalf("a non-finite observed value was digested: %+v", v)
	}
}

// Protocol 2 builds under the PoC numeric profile only (r6 survivor: the profile guard could be left out).
func TestProtocol2BuildsUnderThePoCProfileOnly(t *testing.T) {
	empty, err := materialized.NewMaterializedObject(map[string]materialized.MaterializedField{}, map[string]struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	_, refusal, err := EvaluateAndBuildV2(empty, empty, conformance.NewObservation(), plan.ConformancePlanV2{}, elemid.Profile(99))
	if err != nil || refusal == nil || refusal.Code != plan.CodePlanInvalid {
		t.Fatalf("another profile: refusal %+v, error %v", refusal, err)
	}
}
