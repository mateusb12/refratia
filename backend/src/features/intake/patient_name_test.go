package intake

import "testing"

// An exam without a local name reader, or an unreadable file, is an error,
// never an empty name.
func TestLocalPatientNameRejectsUnreadable(t *testing.T) {
	for _, examType := range []string{"", "refractometry", "pentacam_corneal_tomography", "iol_calculation"} {
		if name, err := localPatientName(t.Context(), examType, []byte("not a pdf")); err == nil {
			t.Errorf("%q: accepted with name %q", examType, name)
		}
	}
}
