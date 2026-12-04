package pentacam

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

// shape masks the digits: patient dates must never reach test logs.
func shape(s string) string { return regexp.MustCompile(`\d`).ReplaceAllString(s, "#") }

// A date is read in full or not at all (never with a lost digit); the exam
// date may be absent on a screen that prints a single date.
func TestIdentityRealDocumentsReadFullDates(t *testing.T) {
	files := testcorpus.Glob(t, "*/PENTACAM*.pdf")
	full := regexp.MustCompile(`^\d{1,2}/\d{1,2}/\d{4}$`)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		slug := filepath.Base(filepath.Dir(f)) + "/" + filepath.Base(f)[:11]
		id, err := ExtractIdentity(context.Background(), data)
		if err != nil {
			t.Errorf("%s: %v", slug, err)
			continue
		}
		t.Logf("%s birth=%s exam=%s issue=%q", slug, shape(id.BirthDateRaw), shape(id.ExamDateRaw), id.BirthDateIssue)
		if id.BirthDateIssue != "" || !full.MatchString(id.BirthDateRaw) || (id.ExamDateRaw != "" && !full.MatchString(id.ExamDateRaw)) {
			t.Errorf("%s: unreadable or malformed identity dates", slug)
		}
	}
}
