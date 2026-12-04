package pentacam

import (
	"testing"

	"refratia/backend/src/features/fileIdentification/extractionfields"
)

// Hints are merged by Spec (last wins), so two keys sharing a Spec make the
// reported hint depend on map order.
func TestAnchorFieldSpecsAreUniquePerKey(t *testing.T) {
	keyOf := map[string]string{}
	for _, field := range anchorFields {
		if key, seen := keyOf[field.Spec]; seen && key != field.Key {
			t.Errorf("spec %q shared by keys %q and %q", field.Spec, key, field.Key)
		}
		keyOf[field.Spec] = field.Key
		rule := field.Spec
		if field.Rule != "" {
			rule = field.Rule
		}
		if _, ok := extractionfields.RuleFor(examKey, rule); !ok {
			t.Errorf("key %q: no field_spec rule %q", field.Key, rule)
		}
	}
}
