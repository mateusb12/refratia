package examtype

import (
	"encoding/json"
	"os"
	"testing"
)

// frontend/tests/filename-vectors.json is shared with the frontend's
// classifyFilename (tests/contracts.test.mjs): both read every name the same.
func TestFilenameVectors(t *testing.T) {
	raw, err := os.ReadFile("../../../../frontend/tests/filename-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors map[string]*struct{ ExamType, Eye string }
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for name, want := range vectors {
		examType, eye, ok := FromFilename(name)
		switch {
		case want == nil && ok:
			t.Errorf("%s: got %s %s, want none", name, examType, eye)
		case want != nil && (!ok || examType != want.ExamType || eye != want.Eye):
			t.Errorf("%s: got %s %s %v, want %s %s", name, examType, eye, ok, want.ExamType, want.Eye)
		}
	}
}
