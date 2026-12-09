package plan

import (
	"testing"

	"github.com/CentralInfraCore/cic-primitive-engine/go/conformance"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
)

// the command refuses two entries of one path itself; a library caller can still hand them over
func TestTheLibraryRefusesTwoSpellingsWithDifferentCoverages(t *testing.T) {
	empty, err := materialized.NewMaterializedObject(map[string]materialized.MaterializedField{}, map[string]struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	obs := conformance.NewObservation()
	obs.Set("a", conformance.CoverageObserved)
	obs.Set("/a", conformance.CoverageAbsent)
	_, r := EvaluateChecked(empty, empty, obs, ConformancePlan{})
	if r == nil || r.Code != CodeCoverageContradiction {
		t.Fatalf("refusal %+v", r)
	}
}
