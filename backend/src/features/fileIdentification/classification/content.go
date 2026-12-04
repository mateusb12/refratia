package classification

import (
	"context"
	"regexp"
	"strings"

	"refratia/backend/src/features/examParsers/retinography"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/ocr"
	pdfutil "refratia/backend/src/shared/pdf"
)

// Printed-title signatures per device. They identify the document by what is
// on the page, independently of the file name.
var contentSignatures = []struct {
	examType string
	pattern  *regexp.Regexp
}{
	{examtype.Pentacam, regexp.MustCompile(`(?i)pentacam|oculus\s*optik`)},
	{examtype.IOLCalculation, regexp.MustCompile(`(?i)eyesuite|calculation\s*id`)},
	{examtype.TopographyOther, regexp.MustCompile(`(?i)\bT[CP]-?15\b|topograph`)},
	{examtype.Refractometry, regexp.MustCompile(`(?i)\bPRK-?\d|\[REF\]|auto\s*ref`)},
}

// ClassifyText returns the exam type whose device signature appears in text,
// or "" when none (or more than one) does.
func ClassifyText(text string) string {
	found := ""
	for _, signature := range contentSignatures {
		if signature.pattern.MatchString(text) {
			if found != "" {
				return ""
			}
			found = signature.examType
		}
	}
	return found
}

var topographyExamHeader = regexp.MustCompile(`#\s*\d+\s*-\s*\d{1,2}/\d{1,2}/\d{4}`)

// TopographyEye: a TP-15 report prints one result column per exam, each headed
// "#<id> - <date>". Two columns hold both eyes (AO); a single one does not say
// which eye it is, so the eye stays unknown.
func TopographyEye(text string) string {
	if len(topographyExamHeader.FindAllString(text, -1)) >= 2 {
		return "AO"
	}
	return ""
}

// ClassifyContentEye identifies a document from its content: the PDF text
// layer when it has one, otherwise an OCR of the first page at low resolution
// (enough for the title band); for images, a refractometer ticket title or the
// retina-camera legend mode. It also returns the eye when the document itself
// states it (never taken from the file name). "" means unknown. Errors are not
// fatal: classification then falls back to the file name.
func ClassifyContentEye(ctx context.Context, contentType string, data []byte) (string, string, error) {
	if contentType == "application/pdf" {
		_, layer, err := pdfutil.Inspect(ctx, data)
		if err != nil {
			return "", "", err
		}
		if len(strings.Fields(layer)) >= 5 {
			if t := ClassifyText(layer); t != "" {
				if t == examtype.TopographyOther {
					return t, TopographyEye(layer), nil
				}
				return t, "", nil
			}
		}
		page, err := pdfutil.RenderPageAtDPI(ctx, data, 1, 100)
		if err != nil {
			return "", "", err
		}
		text, err := ocr.Recognize(ctx, page, 11, "", false)
		if err != nil {
			return "", "", err
		}
		return ClassifyText(text), "", nil
	}

	if strings.HasPrefix(strings.ToLower(contentType), "image/") {
		// A phone photo of a refractometer ticket.
		if img, err := ocr.DecodeImage(data); err == nil {
			b := img.Bounds()
			gray := ocr.PrepareGray(img, b, 1, 0)
			if png, err := ocr.EncodePNG(gray); err == nil {
				if text, err := ocr.Recognize(ctx, png, 11, "", false); err == nil {
					if t := ClassifyText(text); t == examtype.Refractometry {
						return t, "", nil
					}
				}
			}
		}
		if mode, err := retinography.Mode(ctx, data); err == nil && mode == retinography.ModeCornea {
			return examtype.AnteriorSegment, "", nil
		}
	}
	return "", "", nil
}
