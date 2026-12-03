package intake

import (
	"os"
	"path/filepath"
	"testing"
)

// Regression: Pentacam pages with a bare "ID:" / "Nome:" label (no value beside
// it) used to be blocked as "identificador ainda visível".
func TestAnonymizerRedactsBareLabelsOnRealPentacam(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: full OCR of real documents")
	}
	files, _ := filepath.Glob("../../../../frontend/data/creso-aversa/PENTACAM*.pdf")
	if len(files) == 0 {
		t.Skip("no local documents")
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file := UploadedFile{Data: data, Metadata: FileMetadata{Filename: filepath.Base(path), ContentType: "application/pdf"}}
		if _, err := anonymizeClaudeFile(t.Context(), file); err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
}
