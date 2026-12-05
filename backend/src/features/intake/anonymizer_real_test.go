package intake

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/testcorpus"
)

// corpusPatient loads a corpus folder as classified uploads and resolves its
// identity locally from the EyeSuite, exactly like the Claude phases do.
func corpusPatient(t *testing.T, folder string) ([]UploadedFile, string, string) {
	t.Helper()
	files := []UploadedFile{}
	for _, path := range testcorpus.Glob(t, folder+"/*") {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		contentType := "image/jpeg"
		if strings.HasSuffix(strings.ToLower(name), ".pdf") {
			contentType = "application/pdf"
		}
		examType, eye, _ := examtype.FromFilename(name)
		files = append(files, UploadedFile{Data: data, Metadata: FileMetadata{Filename: name, ContentType: contentType, ExamType: examType, Eye: eye}})
	}
	identity, _, _, err := claudePatientIdentity(t.Context(), files, LocalIdentity{})
	if err != nil {
		t.Fatal(err)
	}
	patient := identity["patient"].(map[string]any)
	return files, fmt.Sprint(patient["full_name"]), fmt.Sprint(patient["birth_date"])
}

// Regression: Pentacam pages with a bare "ID:" / "Nome:" label (no value beside
// it) used to be blocked as "identificador ainda visível".
func TestAnonymizerRedactsBareLabelsOnRealPentacam(t *testing.T) {
	path := testcorpus.Glob(t, "creso-aversa/PENTACAM*.pdf")[0]
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file := UploadedFile{Data: data, Metadata: FileMetadata{Filename: filepath.Base(path), ContentType: "application/pdf", ExamType: examtype.Pentacam}}
	targets, err := newAnonymizerTargets("Creso Aversa Martinelli", "1979-12-14", nil)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := anonymizerPages(t.Context(), file.Data, file.Metadata.ContentType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := redactUntilClean(t.Context(), pages[0], 0, targets); err != nil {
		t.Fatal(err)
	}
}

// Regression (Rosenilda case, 2026-12-05): the birth date ("Nasc.:", OCR'd as
// "1241/1977") and surname parts absent from the filenames reached Claude.
// The first Pentacam page is enough to catch the reported leaked identity.
func TestAnonymizedRosenildaPagesCarryNoIdentifier(t *testing.T) {
	files, name, birth := corpusPatient(t, "rosenilda")
	targets, err := newAnonymizerTargets(name, birth, files)
	if err != nil {
		t.Fatal(err)
	}
	nameParts := map[string]bool{}
	for _, part := range strings.Fields(normalizeAnonWords(name)) {
		if len(part) >= 3 && !nameConnectors[part] {
			nameParts[part] = true
		}
	}
	for _, file := range files {
		if file.Metadata.ExamType != examtype.Pentacam {
			continue
		}
		pages, err := anonymizerPages(t.Context(), file.Data, file.Metadata.ContentType)
		if err != nil {
			t.Fatal(err)
		}
		redacted, err := redactUntilClean(t.Context(), pages[0], 0, targets)
		if err != nil {
			t.Errorf("%s: anonymization failed: %v", file.Metadata.Filename, err)
			break
		}
		tsv, err := ocr.Recognize(t.Context(), redacted, 3, "", true)
		if err != nil {
			t.Errorf("%s: %v", file.Metadata.Filename, err)
			break
		}
		for _, word := range tsvWords(tsv) {
			upper := normalizeAnonWords(word.Text)
			digits := anonymizerNonDigit.ReplaceAllString(word.Text, "")
			for _, part := range strings.Fields(upper) {
				if nameParts[part] {
					t.Errorf("%s: a name part is still readable", file.Metadata.Filename)
				}
			}
			if strings.Contains(digits, birth[:4]) || strings.HasPrefix(upper, "NASC") {
				t.Errorf("%s: birth date/label still readable", file.Metadata.Filename)
			}
		}
		break
	}
}

// normalizeAnonWords is normalizeAnon keeping word breaks.
func normalizeAnonWords(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' || r == '.' || r == ':' || r == ';' })
	for index, word := range words {
		words[index] = normalizeAnon(word)
	}
	return strings.Join(words, " ")
}
