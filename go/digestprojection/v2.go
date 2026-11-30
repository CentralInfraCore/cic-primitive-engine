package digestprojection

import (
	"sort"

	"github.com/CentralInfraCore/cic-primitive-engine/go/canonical"
	"github.com/CentralInfraCore/cic-primitive-engine/go/plan"
)

// PlanDigestProjectionV2 is the digest projection of a protocol 2 plan. It carries the path and identity scheme names, so that a
// plan digest of one scheme can never be taken for another's, and it keeps each collection's keys in the schema's DECLARED order
// with their types (the order is part of the identity: [{name=..,zone=..}] differs from [{zone=..,name=..}]); scalars, collections
// and elements are sorted byte-wise by path so the digest does not depend on how the plan was written.
func PlanDigestProjectionV2(cp plan.ConformancePlanV2, profile string) map[string]interface{} {
	scalars := append([]plan.FieldPlan(nil), cp.Scalars...)
	sort.SliceStable(scalars, func(i, j int) bool { return scalars[i].Path < scalars[j].Path })
	scalarEntries := make([]interface{}, len(scalars))
	for i, fp := range scalars {
		scalarEntries[i] = fieldPlanEntry(fp)
	}
	colls := append([]plan.CollectionPlanV2(nil), cp.Collections...)
	sort.SliceStable(colls, func(i, j int) bool { return colls[i].Path < colls[j].Path })
	collEntries := make([]interface{}, len(colls))
	for i, c := range colls {
		keys := make([]interface{}, len(c.Keys))
		for k, key := range c.Keys {
			keys[k] = map[string]interface{}{"name": key.Name, "type": key.Type}
		}
		els := append([]plan.FieldPlan(nil), c.Elements...)
		sort.SliceStable(els, func(a, b int) bool { return els[a].Path < els[b].Path })
		elEntries := make([]interface{}, len(els))
		for e, fp := range els {
			elEntries[e] = fieldPlanEntry(fp)
		}
		collEntries[i] = map[string]interface{}{"path": c.Path, "keys": keys, "elements": elEntries}
	}
	return map[string]interface{}{
		"path_scheme":     plan.PathScheme,
		"identity_scheme": plan.IdentityScheme,
		"numeric_profile": profile,
		"scalars":         scalarEntries,
		"collections":     collEntries,
	}
}

// ConformancePlanDigestV2 is digest(canonical bytes of PlanDigestProjectionV2): the scheme names and the numeric profile are inside
// the digested bytes, so a verdict cannot be re-labelled with another scheme or profile without its plan digest changing.
func ConformancePlanDigestV2(cp plan.ConformancePlanV2, profile string) (string, error) {
	b, err := canonical.ToCanonicalJSON(PlanDigestProjectionV2(cp, profile))
	if err != nil {
		return "", err
	}
	return canonical.Digest(b), nil
}
