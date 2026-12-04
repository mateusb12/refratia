package eyesuite

import (
	"context"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

func TestExtractPDFMariaGoreteIdentity(t *testing.T) {
	data := testcorpus.Read(t, "maria-gorete/BIOMETRIA AO MARIA GORETE.pdf")

	result, err := ExtractPDF(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if result.Identity == nil {
		t.Fatalf("identidade não extraída: %#v", result)
	}
	// Printed "27/10/26 - 11:51" (benchmark/groundtruth/maria-gorete.json).
	if result.Identity.TimestampRaw != "2026-10-27 11:51" || result.Identity.BirthDateRaw != "21/03/1962" {
		t.Fatalf("identidade inesperada: %#v", result.Identity)
	}
}
