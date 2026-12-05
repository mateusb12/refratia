package intake

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	pdfutil "refratia/backend/src/shared/pdf"
)

func TestAnonymizerMasksLabeledIdentityAndFilenameToken(t *testing.T) {
	words := []anonymizerWord{
		{Text: "Nome:", Box: image.Rect(10, 10, 60, 30)},
		{Text: "Maria", Box: image.Rect(70, 10, 130, 30)},
		{Text: "Gorete", Box: image.Rect(135, 10, 200, 30)},
		{Text: "K1", Box: image.Rect(10, 100, 30, 120)},
	}
	boxes := anonymizerBoxes(words, anonymizerTargets{tokens: map[string]bool{"MARIA": true, "GORETE": true}, birthYear: "1950"})
	if len(boxes) != 1 || boxes[0] != image.Rect(10, 10, 200, 30) {
		t.Fatalf("identity boxes = %#v", boxes)
	}
}

// The anonymized upload must be pixels only: one page per image, at the
// image's size, and no text layer a model could read identity from.
func TestImagesToPDFIsRasterOnly(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	pdfData, err := imagesToPDF([][]byte{pngData.Bytes(), pngData.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	pages, text, err := pdfutil.Inspect(t.Context(), pdfData)
	if err != nil || pages != 2 || strings.TrimSpace(text) != "" {
		t.Fatalf("pages=%d text=%q err=%v; want 2 pages, no text", pages, text, err)
	}
	rendered, err := pdfutil.RenderPageAtDPI(t.Context(), pdfData, 1, 72)
	if err != nil {
		t.Fatal(err)
	}
	page, _, err := image.Decode(bytes.NewReader(rendered))
	if err != nil || page.Bounds().Dx() != 20 || page.Bounds().Dy() != 10 {
		t.Fatalf("rendered page %v (err %v); want 20x10", page.Bounds(), err)
	}
}

func TestLooksLikeDateRejectsMisreadTimes(t *testing.T) {
	for text, want := range map[string]bool{"12/14/1979": true, "14/12/1979": true, "11.04.2026": true, "15-44-22": false, "[15-44-22": false, "44/44/2020": false} {
		if got := looksLikeDate(text); got != want {
			t.Errorf("looksLikeDate(%q) = %v, want %v", text, got, want)
		}
	}
}

// Pentacam prints "Nasc.:" (with a period) and OCR misreads its date; a
// surname that is in no filename must still be caught (Rosenilda case).
func TestAnonymizerTargetsCatchPentacamLabelMisreadDateAndNameParts(t *testing.T) {
	targets, err := newAnonymizerTargets("Ana Lúcia de Souza", "1961-03-08", []UploadedFile{{Metadata: FileMetadata{Filename: "PENTACAM OD ANA.pdf"}}})
	if err != nil {
		t.Fatal(err)
	}
	words := []anonymizerWord{
		{Text: "Nasc.:", Box: image.Rect(10, 10, 60, 30)},
		{Text: "08/03/1961", Box: image.Rect(70, 10, 160, 30)},
		{Text: "Olho:", Box: image.Rect(180, 10, 220, 30)},
	}
	if boxes := anonymizerBoxes(words, targets); len(boxes) != 1 || boxes[0] != image.Rect(10, 10, 160, 30) {
		t.Fatalf("Nasc.: label and value not redacted together: %v", boxes)
	}
	for text, want := range map[string]bool{
		"0843/1961": true, "1961.": true, "SOUZA,": true, "LUCIA": true, "Lúcia": true, "S0UZA": true, "ANA": true,
		"1961": false, "DE": false, "K1": false, "41.1": false, "PENTACAM": false, "SOUZAAAA": false,
	} {
		if got := targets.identifies(text); got != want {
			t.Errorf("identifies(%q) = %v, want %v", text, got, want)
		}
	}
	if _, err := newAnonymizerTargets("", "1961-03-08", nil); err == nil {
		t.Error("no name: must fail closed")
	}
	if _, err := newAnonymizerTargets("Ana Souza", "", nil); err == nil {
		t.Error("no birth date: must fail closed")
	}
}

// A review authorizes only the originals, identity and anonymizer version it
// was made with.
func TestAnonymizationManifestFailsClosedOnAnyChange(t *testing.T) {
	originals := []UploadedFile{{Metadata: FileMetadata{SHA256: "aaa"}}, {Metadata: FileMetadata{SHA256: "bbb"}}}
	identity := anonymizationIdentitySHA("Ana Souza", "1961-03-08")
	valid := func() anonymizationManifest {
		return anonymizationManifest{Version: anonymizerVersion, IdentitySHA: identity, Files: []anonymizationManifestFile{
			{OriginalSHA: "aaa", AnonymizedSHA: "x", Key: "k1"}, {OriginalSHA: "bbb", AnonymizedSHA: "y", Key: "k2"}}}
	}
	if err := valid().authorizes(identity, originals); err != nil {
		t.Fatalf("valid review rejected: %v", err)
	}
	if identity != anonymizationIdentitySHA(" ana  souza ", "1961-03-08") {
		t.Error("identity fingerprint must ignore case and spacing")
	}
	cases := map[string]func(*anonymizationManifest) ([]UploadedFile, string){
		"original changed": func(*anonymizationManifest) ([]UploadedFile, string) {
			return []UploadedFile{originals[0], {Metadata: FileMetadata{SHA256: "ccc"}}}, identity
		},
		"file added": func(*anonymizationManifest) ([]UploadedFile, string) {
			return append(originals, originals[0]), identity
		},
		"identity changed": func(*anonymizationManifest) ([]UploadedFile, string) {
			return originals, anonymizationIdentitySHA("Ana Souza", "1961-08-03")
		},
		"old anonymizer":  func(m *anonymizationManifest) ([]UploadedFile, string) { m.Version = 1; return originals, identity },
		"legacy manifest": func(m *anonymizationManifest) ([]UploadedFile, string) { m.IdentitySHA = ""; return originals, "" },
		"copy hash missing": func(m *anonymizationManifest) ([]UploadedFile, string) {
			m.Files[1].AnonymizedSHA = ""
			return originals, identity
		},
	}
	for name, mutate := range cases {
		manifest := valid()
		files, id := mutate(&manifest)
		if err := manifest.authorizes(id, files); err == nil {
			t.Errorf("%s: authorized", name)
		}
	}
}

func TestWithinOneEdit(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"PEREIRA", "PEREIRA", true}, {"PEREIRA", "PERE1RA", true}, {"PEREIRA", "PEREIR", true}, {"PEREIRA", "PEREIRAS", true}, {"PEREIRA", "PERERA", true}, {"PEREIRA", "PERRIRO", false}, {"PEREIRA", "PEREI", false}} {
		if got := withinOneEdit(c.a, c.b); got != c.want {
			t.Errorf("withinOneEdit(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
