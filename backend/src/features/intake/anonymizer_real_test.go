package intake

import (
	"os"
	"path/filepath"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

// Regression: Pentacam pages with a bare "ID:" / "Nome:" label (no value beside
// it) used to be blocked as "identificador ainda visível".
func TestAnonymizerRedactsBareLabelsOnRealPentacam(t *testing.T) {
	files := testcorpus.Glob(t, "creso-aversa/PENTACAM*.pdf")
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
