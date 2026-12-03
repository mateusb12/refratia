package eyesuite

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The header-band OCR must read the same identity as the full-page OCR.
func TestExtractIdentityBandMatchesFullPage(t *testing.T) {
	files, _ := filepath.Glob("../../../../../frontend/data/*/EYESUITE*.pdf")
	if len(files) == 0 {
		t.Skip("no local EyeSuite documents")
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		full, err := ExtractPDF(t.Context(), data)
		fullTime := time.Since(start)
		if err != nil || full.Identity == nil {
			t.Logf("%s: full page has no identity, skipped", filepath.Base(path))
			continue
		}
		start = time.Now()
		band, err := ExtractIdentity(t.Context(), data)
		t.Logf("%s: full page %v, header band %v", filepath.Base(path), fullTime, time.Since(start))
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
		if band.FullName != full.Identity.FullName || band.BirthDateRaw != full.Identity.BirthDateRaw {
			t.Errorf("%s: band %+v != full %+v", filepath.Base(path), *band, *full.Identity)
		}
	}
}
