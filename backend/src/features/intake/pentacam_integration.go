package intake

import (
	"context"

	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/shared/examtype"
	progress "refratia/backend/src/shared/progress"
)

func extractPentacam(executionContext context.Context, file UploadedFile, analysis map[string]any) error {
	progress.Report(executionContext, 2, "pentacam", "Identificando lateralidade do Pentacam")
	eye, errorValue := pentacam.DetectEye(executionContext, file.Data)
	if errorValue != nil {
		return errorValue
	}
	eyeLabel := "olho direito"
	if eye == "OS" {
		eyeLabel = "olho esquerdo"
	}
	progress.Report(executionContext, 8, "pentacam", "Pentacam — "+eyeLabel)
	eyeExam, hints, errorValue := pentacam.ExtractPDFWithHints(progress.WithRange(executionContext, 8, 96), file.Data)
	if errorValue != nil {
		return errorValue
	}
	identity, identityErr := pentacam.ExtractIdentity(executionContext, file.Data)

	errorValue = writeFile(analysis, file, func(fieldHints fieldHints) error {
		if identityErr != nil {
			recordIdentityNotRead(analysis, file, eye)
		} else {
			mergeLocalPatientIdentity(analysis, identityReading(file.Metadata.Filename, identity.FullName, identity.BirthDateRaw, identity.ExamDateRaw, examSpecs[examtype.Pentacam].dateOrder))
			if identity.BirthDateIssue != "" {
				// "conflicting": out-of-range birth date (not before the exam, age
				// outside 18..110); "missing": no page printed a complete date.
				// Never persisted, always flagged. Identity fields carry no raw text.
				message := "data de nascimento implausível em relação à data do exame"
				if identity.BirthDateIssue == "missing" {
					message = "data de nascimento não lida (nenhuma tela com a data completa)"
				}
				appendDiagnostic(analysis, map[string]any{
					"file_sha256": file.Metadata.SHA256, "exam_type": examtype.Pentacam, "eye": eye,
					"field": "birth_date", "status": identity.BirthDateIssue, "stage": "validation", "error": message,
				})
			}
		}
		mergeLocalPentacamExam(analysis, eye, file.Metadata.Filename, eyeExam)
		fieldHints.add(examtype.Pentacam, eye, hints)
		return nil
	})
	progress.Report(executionContext, 100, "pentacam", "Pentacam concluído — "+eyeLabel)
	return errorValue
}

// recordIdentityNotRead keeps the failure observable: a Pentacam always leaves
// an identity entry (without values, with its declared date order) and a
// diagnostic per identity field, so a document whose panel could not be read
// is never silently absent from the identity evidence.
func recordIdentityNotRead(analysis map[string]any, file UploadedFile, eye string) {
	entry := localIdentityEntry(file.Metadata.Filename)
	entry["confidence"], entry["date_order"] = "unreadable", examSpecs[examtype.Pentacam].dateOrder
	appendIdentity(analysis, entry)
	for _, field := range []string{"full_name", "birth_date", "exam_date"} {
		appendDiagnostic(analysis, map[string]any{
			"file_sha256": file.Metadata.SHA256, "exam_type": examtype.Pentacam, "eye": eye,
			"field": field, "status": "unreadable", "stage": "region", "error": "painel de identificação não localizado",
		})
	}
}

// mergeLocalPentacamExam writes one Pentacam report (one eye) into the exam.
func mergeLocalPentacamExam(analysis map[string]any, eye, filename string, eyeExam map[string]any) {
	exam := ensureExam(analysis, examtype.Pentacam)
	ensureEyes(exam)[eye] = eyeExam
	addSource(exam, filename)
}
