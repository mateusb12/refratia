package eyesuite

import (
	"context"
	"fmt"
	"image"

	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/parallelwork"
	"refratia/backend/src/shared/progress"

	pdfutil "refratia/backend/src/shared/pdf"
)

type Result struct {
	Exam     map[string]any
	Identity *Identity
}

func ExtractPDF(executionContext context.Context, data []byte) (Result, error) {
	if _, _, errorValue := pdfutil.Inspect(executionContext, data); errorValue != nil {
		return Result{}, errorValue
	}
	return extractPDF(executionContext, data, true)
}

// identityBandFraction: the identity header (name, birth date, Calculation ID)
// sits at ~13% of the page height and the exam timestamp at ~25% on the sample
// EyeSuite reports. ponytail: fixed band; widen it if a layout prints lower.
const identityBandFraction = 0.30

// ExtractIdentity is the fast path for the identity pre-fill: OCR of the
// header band only, 300 DPI first and 450 only when the panel was not read.
func ExtractIdentity(executionContext context.Context, data []byte) (*Identity, error) {
	if _, _, errorValue := pdfutil.Inspect(executionContext, data); errorValue != nil {
		return nil, errorValue
	}
	var lastError error
	for _, dpi := range []int{300, 450} {
		identity, errorValue := extractIdentityBand(executionContext, data, dpi)
		if errorValue == nil {
			return &identity, nil
		}
		lastError = fmt.Errorf("%d DPI: %w", dpi, errorValue)
	}
	return nil, lastError
}

func extractIdentityBand(executionContext context.Context, data []byte, dpi int) (Identity, error) {
	page, errorValue := pdfutil.RenderPageAtDPI(executionContext, data, 1, dpi)
	if errorValue != nil {
		return Identity{}, errorValue
	}
	decoded, errorValue := ocr.DecodeImage(page)
	if errorValue != nil {
		return Identity{}, errorValue
	}
	bounds := decoded.Bounds()
	band := image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Max.X, bounds.Min.Y+int(float64(bounds.Dy())*identityBandFraction))
	cropped, ok := decoded.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return Identity{}, fmt.Errorf("imagem sem recorte")
	}
	bandPNG, errorValue := ocr.EncodePNG(cropped.SubImage(band))
	if errorValue != nil {
		return Identity{}, errorValue
	}
	tsv, errorValue := ocr.RunTesseractTSV(executionContext, bandPNG)
	if errorValue != nil {
		return Identity{}, errorValue
	}
	return parseEyeSuiteIdentityTSV(tsv)
}

type dpiAttempt struct {
	exam       map[string]any
	identity   *Identity
	errorValue error
}

func extractPDF(executionContext context.Context, data []byte, parallelDPI bool) (Result, error) {
	dpis := []int{300, 450}
	attempt := func(executionContext context.Context, dpi int) (dpiAttempt, error) {
		taskIdentifier := fmt.Sprintf("eyesuite-dpi-%d", dpi)
		taskLabel := fmt.Sprintf("OCR da biometria — %d DPI", dpi)
		progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusRunning, 0)

		image, errorValue := pdfutil.RenderPageAtDPI(executionContext, data, 1, dpi)
		if errorValue != nil {
			progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusFailed, 100)
			return dpiAttempt{errorValue: errorValue}, nil
		}

		tsv, errorValue := ocr.RunTesseractTSV(executionContext, image)
		if errorValue != nil {
			progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusFailed, 100)
			return dpiAttempt{errorValue: errorValue}, nil
		}

		exam, errorValue := parseEyeSuiteTSV(tsv)
		if errorValue != nil {
			progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusFailed, 100)
			return dpiAttempt{errorValue: fmt.Errorf("%d DPI: %w", dpi, errorValue)}, nil
		}

		identity, identityError := parseEyeSuiteIdentityTSV(tsv)
		if identityError != nil {
			progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusFailed, 100)
			return dpiAttempt{
				exam:       exam,
				errorValue: fmt.Errorf("%d DPI identidade: %w", dpi, identityError),
			}, nil
		}

		progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusCompleted, 100)
		return dpiAttempt{exam: exam, identity: &identity}, nil
	}

	attempts := make([]dpiAttempt, len(dpis))
	if parallelDPI {
		results, errorValue := parallelwork.Map(executionContext, dpis, 2, attempt)
		if errorValue != nil {
			return Result{}, errorValue
		}
		attempts = results
	} else {
		for index, dpi := range dpis {
			result, _ := attempt(executionContext, dpi)
			attempts[index] = result
			if result.identity != nil {
				break
			}
		}
	}

	var bestExam map[string]any
	var lastError error
	for _, result := range attempts {
		if result.errorValue != nil {
			lastError = result.errorValue
			if result.exam == nil {
				continue
			}
		}

		if bestExam == nil && result.exam != nil {
			bestExam = result.exam
		}

		if result.identity != nil {
			return Result{
				Exam:     result.exam,
				Identity: result.identity,
			}, nil
		}
	}

	if bestExam != nil {
		return Result{Exam: bestExam}, nil
	}

	if lastError == nil {
		lastError = fmt.Errorf("extração local não produziu resultado")
	}
	return Result{}, fmt.Errorf("EyeSuite: %w", lastError)
}
