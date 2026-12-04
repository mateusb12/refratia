package benchmark

import (
	"testing"

	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/examtype"
)

func TestBenchmarkFilenameUsesCanonicalClassification(t *testing.T) {
	got, errorValue := parseBenchmarkFilename("AUTO AO MARIA GORETE.pdf")
	if errorValue != nil {
		t.Fatalf("expected new filename format to classify: %v", errorValue)
	}
	if got.Key != examtype.Refractometry || got.Label != "AUTO" || got.Eye != "AO" {
		t.Fatalf("unexpected benchmark classification: %+v", got)
	}
	if got, err := parseBenchmarkFilename("BIO__OD__X__Y.pdf"); err != nil || got.Key != examtype.IOLCalculation || got.Label != "EYESUITE" {
		t.Fatalf("legacy alias: %+v %v", got, err)
	}
}

func TestBenchmarkSpecFieldsCountEachEye(t *testing.T) {
	perEye := len(extractionfields.Fields(examtype.Refractometry))
	var result benchmarkResult
	result.addSpecFields(examtype.Refractometry, "AO", examEyes(map[string]any{"eyes": map[string]any{
		"OD": map[string]any{"sphere_d": 1.0, "axis_deg": 90.0},
		"OS": map[string]any{"cylinder_d": -0.5},
	}}))
	if len(result.fields) != 2*perEye || result.extracted != 3 {
		t.Fatalf("got %d/%d, want 3/%d", result.extracted, len(result.fields), 2*perEye)
	}
}

func TestBenchmarkMicroscopyAOIsIncompleteWhenOneEyeIsMissing(t *testing.T) {
	var result benchmarkResult
	result.addSpecFields(examtype.Specular, "AO", examEyes(map[string]any{"eyes": map[string]any{
		"OD": map[string]any{"cell_density_cells_per_mm2": 2403.0},
	}}))
	var od, os bool
	for _, field := range result.fields {
		if field.Key == "cell_density_cells_mm2_od" {
			od = field.Found
		}
		if field.Key == "cell_density_cells_mm2_os" {
			os = !field.Found
		}
	}
	if !od || !os {
		t.Fatalf("OD density found and OS missing expected: %#v", result.fields)
	}
}

// The Pentacam payload is one eye, flat (no "eyes" level): every spec field
// plus the three identity rows.
func TestBenchmarkPentacamFlatPayloadTotals(t *testing.T) {
	exam := map[string]any{
		"anterior_cornea":        map[string]any{"k1_d": 43.1, "k2_d": 44.2},
		"topometric_indices_8mm": map[string]any{"tkc": "-"},
	}
	var result benchmarkResult
	result.addSpecFields(examtype.Pentacam, "OD", func(string) map[string]any { return exam })
	result.addIdentity(true, "MARIA", "", "2026-11-04")
	total := len(extractionfields.Fields(examtype.Pentacam)) + 3
	if len(result.fields) != total || result.extracted != 5 {
		t.Fatalf("got %d/%d, want 5/%d", result.extracted, len(result.fields), total)
	}
	if result.fields[0].Label == "" || result.fields[0].Label == result.fields[0].Key {
		t.Fatalf("field without a display label: %+v", result.fields[0])
	}
	for _, field := range result.fields {
		if field.Key == "k1_d_od" && field.Label != "K1 · OD" {
			t.Fatalf("k1 label = %q", field.Label)
		}
	}
}

// Devices that print the patient always get the name and birth rows, found
// or not; the others only the exam date.
func TestBenchmarkIdentityRows(t *testing.T) {
	var printed, unprinted benchmarkResult
	printed.addIdentity(true, "", "", "")
	unprinted.addIdentity(false, "", "", "2026-11-04")
	if len(printed.fields) != 3 || printed.extracted != 0 {
		t.Fatalf("printing device: %+v", printed)
	}
	if len(unprinted.fields) != 1 || unprinted.fields[0].Key != "identity.exam_date" || unprinted.extracted != 1 {
		t.Fatalf("non-printing device: %+v", unprinted)
	}
}

func TestBenchmarkNoClinicalDataCountsNothing(t *testing.T) {
	var result benchmarkResult
	result.addSpecFields(examtype.Specular, "AO", examEyes(nil))
	if result.extracted != 0 || len(result.fields) == 0 {
		t.Fatalf("got %d/%d", result.extracted, len(result.fields))
	}
}
