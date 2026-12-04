package retinography

import (
	"context"
	"path/filepath"
	"testing"

	"refratia/backend/src/shared/testcorpus"
)

func TestExtractRealRetinaFixtures(
	t *testing.T,
) {
	type fixture struct {
		path         string
		patientID    string
		eye          string
		examDateTime string
	}

	fixtures := []fixture{
		{
			path:         "francisco/RETINA__OD__JOAO_FRANCISCO_DE_AGUIAR__20260828_163710.jpeg",
			patientID:    "JOAO FRANCISCO DE AGUIAR",
			eye:          "OD",
			examDateTime: "2026-08-28 16:37:10",
		},
		{
			path:         "francisco/RETINA__OS__JOAO_FRANCISCO_DE_AGUIAR__20260828_163738.jpeg",
			patientID:    "JOAO FRANCISCO DE AGUIAR",
			eye:          "OS",
			examDateTime: "2026-08-28 16:37:38",
		},
		{
			path:         "rolmey/RETINA__OD__ROLMEY_ARANTES_SILVA__20260730_120822.jpeg",
			patientID:    "ROLMEY ARANTES SILVA",
			eye:          "OD",
			examDateTime: "2026-07-30 12:08:22",
		},
		{
			path:         "rolmey/RETINA__OS__ROLMEY_ARANTES_SILVA__20260730_121009.jpeg",
			patientID:    "ROLMEY ARANTES SILVA",
			eye:          "OS",
			examDateTime: "2026-07-30 12:10:09",
		},
	}

	for _, tc := range fixtures {
		t.Run(
			filepath.Base(tc.path),
			func(t *testing.T) {
				data := testcorpus.Read(t, tc.path)

				result, err := Extract(
					context.Background(),
					data,
				)
				if err != nil {
					t.Fatal(err)
				}

				if result.PatientID != tc.patientID {
					t.Fatalf(
						"patient_id: got=%q want=%q OCR=%q",
						result.PatientID,
						tc.patientID,
						result.RawText,
					)
				}

				if result.Eye != tc.eye {
					t.Fatalf(
						"eye: got=%q want=%q OCR=%q",
						result.Eye,
						tc.eye,
						result.RawText,
					)
				}

				if result.Mode != "Retina" {
					t.Fatalf(
						"mode inesperado: %q",
						result.Mode,
					)
				}

				if result.ExamDateTime != tc.examDateTime {
					t.Fatalf(
						"datetime: got=%q want=%q OCR=%q",
						result.ExamDateTime,
						tc.examDateTime,
						result.RawText,
					)
				}

				eyes, ok := result.Exam["eyes"].(map[string]any)

				if !ok {
					t.Fatalf(
						"eyes ausente: %#v",
						result.Exam,
					)
				}

				eyePayload, ok := eyes[tc.eye].(map[string]any)

				if !ok {
					t.Fatalf(
						"payload de %s ausente: %#v",
						tc.eye,
						eyes,
					)
				}

				if eyePayload["patient_id"] != tc.patientID {
					t.Fatalf(
						"patient_id não preservado: %#v",
						eyePayload,
					)
				}

				if eyePayload["eye"] != tc.eye {
					t.Fatalf(
						"eye não preservado: %#v",
						eyePayload,
					)
				}

				if eyePayload["exam_datetime"] != tc.examDateTime {
					t.Fatalf(
						"exam_datetime não preservado: %#v",
						eyePayload,
					)
				}
			},
		)
	}
}
