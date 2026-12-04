package extractionfields

import "testing"

func TestEveryFieldHasALabel(t *testing.T) {
	for examKey, fields := range Catalog.Fields {
		for name, spec := range fields {
			if spec.Label == "" {
				t.Errorf("%s.%s has no label", examKey, name)
			}
		}
	}
}
