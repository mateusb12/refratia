package refractometry

import (
	"context"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

func TestExtractPDFMariaGoreteAutoRecoversBothEyes(t *testing.T) {
	data := testcorpus.Read(t, "maria-gorete/AUTO AO MARIA GORETE.pdf")

	exam, err := ExtractPDF(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}

	eyes, ok := exam["eyes"].(map[string]any)
	if !ok {
		t.Fatalf("olhos ausentes: %#v", exam)
	}

	// Printed values (benchmark/groundtruth/maria-gorete.json).
	want := map[string]map[string]float64{
		"OD": {"sphere_d": 5, "cylinder_d": -1.5, "axis_deg": 100},
		"OS": {"sphere_d": 4, "cylinder_d": -1.25, "axis_deg": 78},
	}
	for eye, fields := range want {
		payload, ok := eyes[eye].(map[string]any)
		if !ok {
			t.Fatalf("olho %s ausente: %#v", eye, eyes)
		}
		for field, value := range fields {
			if got, ok := payload[field].(float64); !ok || got != value {
				t.Errorf("%s.%s = %#v, want %v", eye, field, payload[field], value)
			}
		}
	}
}
