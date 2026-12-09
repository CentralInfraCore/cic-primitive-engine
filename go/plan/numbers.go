package plan

import (
	"sort"

	"github.com/CentralInfraCore/cic-primitive-engine/go/collection"
	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
)

// CodeRequestInvalid refuses an input before it is evaluated: here, a number no evaluation accepts. It comes before every
// other refusal of an input, an element identity included.
const CodeRequestInvalid = "E_REQUEST_INVALID"

// checkNumbers refuses a number that is not finite, is outside the range of a float64 or is not zero and reads as zero,
// anywhere in either side, planned or not.
func checkNumbers(intent, observed materialized.MaterializedObject) *Refusal {
	for _, side := range []struct {
		name string
		root materialized.MaterializedObject
	}{{"intent", intent}, {"observed", observed}} {
		keys := side.root.Keys()
		sort.Strings(keys)
		for _, k := range keys {
			field, _ := side.root.Get(k)
			value, ok := field.Value()
			if !ok {
				continue
			}
			if at, why := collection.NumberFault(value); why != "" {
				return &Refusal{Code: CodeRequestInvalid, Side: side.name, Detail: "/" + k + at + " " + why}
			}
		}
	}
	return nil
}
