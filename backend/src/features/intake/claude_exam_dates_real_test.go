package intake

import (
	"os"
	"path/filepath"
	"testing"
)

// The anonymizer hides exam dates from Claude; they must come back from the
// local read of the original files (age and flow depend on them).
func TestClaudeLocalExamDatesOnRealPentacam(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: OCR of real documents")
	}
	files, _ := filepath.Glob("../../../../frontend/data/creso-aversa/PENTACAM*.pdf")
	if len(files) == 0 {
		t.Skip("no local documents")
	}
	originals := []UploadedFile{}
	entries := []any{}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		originals = append(originals, UploadedFile{Data: data, Metadata: FileMetadata{Filename: name, ExamType: "pentacam_corneal_tomography"}})
		entries = append(entries, map[string]any{"source": name, "timestamp_lido": "15:43:05", "date_order": "MDY"})
	}
	analysis := map[string]any{"verificacao_identidade": entries}
	claudeLocalExamDates(t.Context(), originals, analysis)
	for _, raw := range entries {
		entry := raw.(map[string]any)
		if !anonymizerDate.MatchString(entry["timestamp_lido"].(string)) {
			t.Errorf("%s: exam date not read locally: %v", entry["source"], entry["timestamp_lido"])
		}
		t.Logf("%s: %v", entry["source"], entry["timestamp_lido"])
	}
}
