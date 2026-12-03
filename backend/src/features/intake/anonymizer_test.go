package intake

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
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

func TestImagesToPDFIsRasterOnly(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 20; x++ {
			img.Set(x, y, color.White)
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	pdfData, err := imagesToPDF([][]byte{pngData.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdfData, []byte("%PDF-1.4")) {
		t.Fatalf("not a PDF: %q", pdfData[:min(20, len(pdfData))])
	}
	if strings.Contains(string(pdfData), "Nome") {
		t.Fatal("raster PDF unexpectedly contains an identity text layer")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestLooksLikeDateRejectsMisreadTimes(t *testing.T) {
	for text, want := range map[string]bool{"12/14/1979": true, "14/12/1979": true, "11.04.2026": true, "15-44-22": false, "[15-44-22": false, "44/44/2020": false} {
		if got := looksLikeDate(text); got != want {
			t.Errorf("looksLikeDate(%q) = %v, want %v", text, got, want)
		}
	}
}
