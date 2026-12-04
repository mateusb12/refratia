package caselayout

import (
	"testing"
	"time"
)

func TestValidIDsMatchTheIntakeStampShape(t *testing.T) {
	for id, want := range map[string]bool{
		"intake-20260815T155045Z-da4bf173": true,
		"intake-20260815T155045Z-zz4bf173": false,
		"intake-20260815T155045Z-da4bf17":  false,
		"intake-20260815T155045Z-da4b-173": false,
		"../../case":                       false,
		"case-20260815T155045Z-da4bf173":   false,
	} {
		if got := ValidIntakeID(id); got != want {
			t.Errorf("ValidIntakeID(%q)=%v want %v", id, got, want)
		}
	}
	for id, want := range map[string]bool{
		"case-20260815T155045Z-da4bf173":   true,
		"intake-20260815T155045Z-da4bf173": false,
		"case-20260815T155045Z-zz4bf173":   false,
		"case-20260815T155045Z-da4bf17":    false,
		"case-../../x":                     false,
		"case-":                            false,
	} {
		if got := ValidCaseID(id); got != want {
			t.Errorf("ValidCaseID(%q)=%v want %v", id, got, want)
		}
	}
	intakeID := NewIntakeID(time.Now())
	if !ValidIntakeID(intakeID) || !ValidCaseID(CaseIDForIntake(intakeID)) {
		t.Fatalf("generated ids must validate: %s", intakeID)
	}
	if !ValidAnonymizationToken(NewAnonymizationToken()) || ValidAnonymizationToken("anon-../x/abc") {
		t.Fatal("anonymization token validation")
	}
}

func TestIsCaseObjectExcludesMarkerAndOtherCases(t *testing.T) {
	caseID := "case-20260815T155045Z-da4bf173"
	for key, want := range map[string]bool{
		CaseObjectKey(caseID, "1-a.pdf"): true,
		MarkerKey(caseID):                false,
		CasePrefix(caseID):               false,
		CaseObjectKey("case-20260815T155045Z-00000000", "a.pdf"): false,
	} {
		if got := IsCaseObject(caseID, key); got != want {
			t.Errorf("IsCaseObject(%q)=%v want %v", key, got, want)
		}
	}
	if got, ok := CaseIDOf(CaseObjectKey(caseID, "x/y.pdf")); !ok || got != caseID {
		t.Errorf("CaseIDOf = %q, %v", got, ok)
	}
}
