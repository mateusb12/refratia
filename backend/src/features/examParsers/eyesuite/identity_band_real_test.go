package eyesuite

import (
	"os"
	"path/filepath"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

// The header-band OCR must read the same identity as the full-page OCR.
func TestExtractIdentityBandMatchesFullPage(t *testing.T) {
	files := testcorpus.Glob(t, "*/EYESUITE*.pdf")
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		full, err := ExtractPDF(t.Context(), data)
		if err != nil || full.Identity == nil {
			t.Fatalf("%s: full page read no identity: %v", filepath.Base(path), err)
		}
		band, err := ExtractIdentity(t.Context(), data)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
		if band.FullName != full.Identity.FullName || band.BirthDateRaw != full.Identity.BirthDateRaw {
			t.Errorf("%s: band %+v != full %+v", filepath.Base(path), *band, *full.Identity)
		}
	}
}
