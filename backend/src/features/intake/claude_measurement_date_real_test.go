package intake

import (
	"encoding/json"
	"strings"
	"testing"

	"refratia/backend/src/shared/examtype"
)

// Regression (Rosenilda case, 2026-12-05): the anonymizer blacks out every
// date, so Claude cannot read the EyeSuite measurement date and both eyes were
// saved without it ("mapping: missing"). It is now read locally from the
// original and written, validated, for both eyes.
func TestClaudeEyeSuiteMeasurementDateReadLocallyForBothEyes(t *testing.T) {
	files, _, _ := corpusPatient(t, "rosenilda")
	var biometry UploadedFile
	for _, file := range files {
		if file.Metadata.ExamType == examtype.IOLCalculation {
			biometry = file
		}
	}
	file := biometry
	file.Metadata.SHA256 = "biometry"
	dates := claudeLocalMeasurementDates(t.Context(), []UploadedFile{file})
	analysis := map[string]any{}
	// Claude's answer for the blacked-out date: nothing usable.
	if _, err := mergeClaudeResult(analysis, file, examtype.IOLCalculation, claudeFileResult{
		ExamType:     examtype.IOLCalculation,
		Measurements: []claudeMeasurement{{Eye: "OD", Field: "al_mm", Status: "read", Value: ptr(23.65), Page: 1}, {Eye: "OS", Field: "measurement_date", Status: "unreadable", Page: 1}},
	}, dates["biometry"]); err != nil {
		t.Fatal(err)
	}
	eyes := analysis["exams"].(map[string]any)[examtype.IOLCalculation].(map[string]any)["eyes"].(map[string]any)
	for _, eye := range []string{"OD", "OS"} {
		if got := eyes[eye].(map[string]any)["measurement_date"]; got != "2026-11-27" {
			t.Errorf("%s measurement_date = %v, want 2026-11-27", eye, got)
		}
	}
	encoded, _ := json.Marshal(analysis["extraction_diagnostics"])
	for _, raw := range analysis["extraction_diagnostics"].([]any) {
		d := raw.(map[string]any)
		if d["field"] == "measurement_date" && d["status"] != "valid" {
			t.Errorf("%s measurement_date diagnostic = %v", d["eye"], d["status"])
		}
	}
	if strings.Count(string(encoded), `"field":"measurement_date"`) != 2 {
		t.Errorf("want one measurement_date diagnostic per eye: %s", encoded)
	}
}
