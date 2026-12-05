package classification

import (
	"context"
	"testing"

	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/testcorpus"
)

// Separate OD/OS Pentacam PDFs whose filename label is misspelt: the eye
// must come from the document.
func TestInspectReadsPentacamEyeFromContent(t *testing.T) {
	for name, want := range map[string]string{
		"rosenilda/PENTACAN OD ROSENILDA.pdf": "OD",
		"rosenilda/PENTACAN OS ROSENILDA.pdf": "OS",
	} {
		item := InspectFile(context.Background(), File{Filename: "PENTACAN.pdf", ContentType: "application/pdf", Data: testcorpus.Read(t, name)})
		if item.RecognizedExamType != examtype.Pentacam || item.RecognizedEye != want {
			t.Errorf("%s: got %q/%q, want %s/%s", name, item.RecognizedExamType, item.RecognizedEye, examtype.Pentacam, want)
		}
	}
}
