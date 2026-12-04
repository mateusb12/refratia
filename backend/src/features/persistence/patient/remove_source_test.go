package patient

import "testing"

func TestRemoveSourceKeepsEyesAnotherDocumentStillCovers(t *testing.T) {
	analysis := map[string]any{
		"source_files": []any{
			map[string]any{"path": "ao.pdf", "exam": "iol_calculation", "eye": "AO"},
			map[string]any{"path": "od.pdf", "exam": "iol_calculation", "eye": "OD"},
		},
		"exams": map[string]any{"iol_calculation": map[string]any{
			"source": []any{"ao.pdf", "od.pdf"},
			"eyes":   map[string]any{"OD": map[string]any{}, "OS": map[string]any{}},
		}},
	}
	if !RemoveSource(analysis, "ao.pdf") {
		t.Fatal("ao.pdf is a source")
	}
	exam := analysis["exams"].(map[string]any)["iol_calculation"].(map[string]any)
	eyes := exam["eyes"].(map[string]any)
	if _, ok := eyes["OD"]; !ok {
		t.Fatal("OD is still covered by od.pdf")
	}
	if _, ok := eyes["OS"]; ok {
		t.Fatal("OS lost its only document")
	}
	if sources := exam["source"].([]any); len(sources) != 1 || sources[0] != "od.pdf" {
		t.Fatalf("source = %v", sources)
	}

	if !RemoveSource(analysis, "od.pdf") {
		t.Fatal("od.pdf is a source")
	}
	if _, ok := analysis["exams"].(map[string]any)["iol_calculation"]; ok {
		t.Fatal("an exam with no sources and no eyes is removed")
	}
	if RemoveSource(analysis, "od.pdf") {
		t.Fatal("already removed")
	}
}
