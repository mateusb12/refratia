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
	boxes := anonymizerBoxes(words, map[string]bool{"MARIA": true, "GORETE": true})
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
