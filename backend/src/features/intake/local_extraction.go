package intake

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"refratia/backend/src/features/examParsers/eyesuite"
	"refratia/backend/src/features/examParsers/refractometry"
	"refratia/backend/src/features/examParsers/retinography"
	"refratia/backend/src/features/examParsers/specularmicroscopy"
	"refratia/backend/src/features/fileIdentification/classification"
	"refratia/backend/src/features/intake/progressTracking"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/profiling"
	progress "refratia/backend/src/shared/progress"
)

// fileOutcome is what processing one file produced; finishFile turns it into
// the file's side effects.
type fileOutcome struct {
	examType, eye string
	status        string
	message       string
	// partial is the message of the "partial" event (the analysis so far)
	// sent before the file_result; "" sends none.
	partial string
	reused  bool // its checkpoint was merged instead of extracting it
}

// extractPatientLocal runs the local extractors over files, reusing stored
// checkpoints when checkpoints is set. Every file gets exactly one
// file_result. Only a checkpoint storage failure is an error.
func extractPatientLocal(executionContext context.Context, files []UploadedFile, checkpoints *checkpointer) (map[string]any, error) {
	analysis := map[string]any{"exams": map[string]any{}}
	for index, file := range files {
		fileCtx := progress.WithRange(executionContext, index*100/len(files), (index+1)*100/len(files))
		fileCtx = progress.WithFilename(progress.TrackFileProgress(fileCtx), file.Metadata.Filename)
		fileCtx = profiling.WithDoc(fileCtx, index)
		docSpan := profiling.Start(fileCtx, "doc").Set("content_type", file.Metadata.ContentType).Set("bytes", file.Metadata.Size).Set("declared_type", file.Metadata.ExamType)
		startAuditFile(fileCtx, file)
		if errorValue := processFile(fileCtx, file, fmt.Sprintf("Processando documento %d/%d", index+1, len(files)), analysis, checkpoints, docSpan); errorValue != nil {
			docSpan.End(errorValue)
			return nil, errorValue
		}
		docSpan.End(fileCtx.Err())
	}
	return analysis, nil
}

func processFile(fileCtx context.Context, file UploadedFile, progressMessage string, analysis map[string]any, checkpoints *checkpointer, docSpan *profiling.Span) error {
	if checkpoints != nil {
		span := profiling.Start(fileCtx, "checkpoint.prepare")
		outcome, miss, errorValue := checkpoints.reuse(fileCtx, file, analysis)
		span.Set("reused", outcome != nil).Set("miss", miss).End(errorValue)
		docSpan.Set("reused", outcome != nil)
		if errorValue != nil {
			return errorValue
		}
		if outcome != nil {
			return finishFile(fileCtx, file, *outcome, analysis, nil, nil)
		}
	}

	start := snapshotExtraction(analysis)
	classifySpan := profiling.Start(fileCtx, "classify")
	examType, eye := resolveLocalClassification(fileCtx, file, analysis)
	classifySpan.Set("exam_type", examType).End(nil)
	docSpan.Set("exam_type", examType)
	progress.Report(fileCtx, 2, "document", progressMessage)

	extractSpan := profiling.Start(fileCtx, "extract").Set("exam_type", examType)
	outcome := extractLocalFile(fileCtx, file, examType, eye, analysis)
	extractSpan.End(fileCtx.Err())
	return finishFile(fileCtx, file, outcome, analysis, checkpoints, &start)
}

// finishFile performs the side effects of one file's outcome, in order: the
// "partial" event, the checkpoint of a fresh complete result (a storage
// failure turns the file failed and is returned), the audit entry and the
// file's single file_result.
func finishFile(executionContext context.Context, file UploadedFile, outcome fileOutcome, analysis map[string]any, checkpoints *checkpointer, start *extractionStart) error {
	filename := file.Metadata.Filename
	if outcome.partial != "" {
		emitPartial(executionContext, filename, outcome.partial, analysis)
	}
	var storageError error
	if checkpoints != nil && start != nil {
		var eligibility string
		eligibility, storageError = checkpoints.save(executionContext, file, outcome, analysis, *start)
		profiling.Start(executionContext, "checkpoint.eligibility").Set("result", eligibility).End(nil)
		if storageError != nil {
			outcome.status, outcome.message = progress.FileFailed, "Extração concluída, mas o resultado não pôde ser salvo"
		}
	}
	progressTracking.From(executionContext).FinishFile(filename, func(entry *progressTracking.File) {
		entry.ExamType, entry.Eye, entry.Outcome, entry.Message, entry.Reused = outcome.examType, outcome.eye, outcome.status, outcome.message, outcome.reused
		if outcome.reused {
			entry.Outcome = "reused"
		}
	})
	var result map[string]any
	if outcome.status == progress.FileExtracted || outcome.status == progress.FilePartial {
		result = analysis
	}
	emitFileResult(executionContext, fileResult{Filename: filename, ExamType: outcome.examType, Eye: outcome.eye, Status: outcome.status, Message: outcome.message, Analysis: result, Reused: outcome.reused})
	return storageError
}

// fileResult is the payload of a file_result event.
type fileResult struct {
	Filename, ExamType, Eye, Status, Message string
	Analysis                                 map[string]any
	Reused                                   bool
}

func emitFileResult(executionContext context.Context, result fileResult) {
	payload := map[string]any{"filename": result.Filename, "examType": result.ExamType, "eye": result.Eye, "status": result.Status, "message": result.Message}
	if result.Analysis != nil {
		payload["analysis"] = result.Analysis
	}
	if result.Reused {
		payload["reused"] = true
	}
	progress.Emit(executionContext, progress.Event{Type: progress.EventFileResult, Percent: 100, Stage: "file_result", Message: result.Message, Filename: result.Filename, Payload: payload})
}

func emitPartial(executionContext context.Context, filename, message string, analysis map[string]any) {
	progress.Emit(executionContext, progress.Event{Type: progress.EventPartial, Percent: 100, Stage: "result", Message: message, Filename: filename, Payload: analysis})
}

// errAnteriorSegmentPhoto marks a retina-camera image shot in "Mode Cornea".
var errAnteriorSegmentPhoto = errors.New("foto de segmento anterior")

// extractLocalFile runs the extractor of the contract exam type, writing its
// result into analysis; an extractor's error is recorded as a diagnostic.
func extractLocalFile(executionContext context.Context, file UploadedFile, examType, eye string, analysis map[string]any) fileOutcome {
	outcome := fileOutcome{examType: examType, eye: eye}
	finish := func(status, message, partial string) fileOutcome {
		outcome.status, outcome.message, outcome.partial = status, message, partial
		return outcome
	}
	failed := func(stage, message string, cause error) fileOutcome {
		progress.Report(executionContext, 96, stage, message)
		if cause != nil {
			recordExtractionFailure(analysis, file, examType, eye, cause)
		}
		return finish(progress.FileFailed, message, "")
	}
	extracted := func(stage, partial, message string) fileOutcome {
		progress.Report(executionContext, 96, stage, partial)
		return finish(progress.FileExtracted, message, partial)
	}
	isPDF := file.Metadata.ContentType == "application/pdf"
	ranged := progress.WithRange(executionContext, 8, 96)

	switch examType {
	case examtype.Retinography:
		progress.Report(executionContext, 8, "retinography_preprocess", "Extraindo retinografia")
		errorValue := extractRetinography(ranged, file, analysis)
		switch {
		case errorValue == nil:
			return finish(progress.FileExtracted, "Retinografia extraída por OCR local", "Retinografia concluída")
		case errors.Is(errorValue, errAnteriorSegmentPhoto):
			// Same camera, "Mode Cornea": recognised, out of protocol.
			outcome.examType = examtype.AnteriorSegment
			progress.Report(executionContext, 96, outcome.examType, "Foto de segmento anterior identificada")
			return finish(progress.FileIdentified, "Foto de segmento anterior (fora do protocolo): identificada, sem extração clínica", "")
		default:
			return failed("retinography_parse", "Retinografia não pôde ser extraída localmente", errorValue)
		}

	case examtype.Specular:
		progress.Report(executionContext, 8, "microscopy_preprocess", "Extraindo microscopia especular")
		if errorValue := extractSpecular(ranged, file, analysis); errorValue != nil {
			return failed("microscopy_parse", "Microscopia especular não pôde ser extraída localmente", errorValue)
		}
		if specularMicroscopyFileNeedsFallback(analysis, file) {
			return finish(progress.FilePartial, "Microscopia especular parcialmente extraída", "Microscopia especular parcial")
		}
		return finish(progress.FileExtracted, "Microscopia especular extraída", "Microscopia especular concluída")

	case examtype.Refractometry:
		progress.Report(executionContext, 8, "refractometry", "Extraindo refratometria")
		if errorValue := extractRefractometry(ranged, file, analysis); errorValue != nil {
			return failed("refractometry", "Refratometria não pôde ser extraída localmente", errorValue)
		}
		return extracted("refractometry", "Refratometria concluída", "Refratometria extraída localmente")

	case examtype.IOLCalculation:
		if !isPDF {
			return failed("eyesuite", "EyeSuite exige PDF", nil)
		}
		progress.Report(executionContext, 8, "eyesuite", "Extraindo biometria EyeSuite")
		if errorValue := extractEyeSuite(executionContext, file, analysis); errorValue != nil {
			return failed("eyesuite", "EyeSuite não pôde ser extraído localmente", errorValue)
		}
		return extracted("eyesuite", "EyeSuite concluído", "EyeSuite extraído")

	case examtype.Pentacam:
		if !isPDF {
			return failed("pentacam", "Pentacam exige PDF", nil)
		}
		progress.Report(executionContext, 8, "pentacam", "Extraindo Pentacam")
		if errorValue := extractPentacam(ranged, file, analysis); errorValue != nil {
			return failed("pentacam", "Pentacam não pôde ser extraído localmente", errorValue)
		}
		return extracted("pentacam", "Pentacam concluído", "Pentacam extraído")

	case examtype.AnteriorSegment, examtype.TopographyOther, examtype.OCT:
		// Recognised, out of the extraction protocol: kept for identity and
		// record counting only.
		progress.Report(executionContext, 96, examType, "Arquivo identificado; sem extrator clínico no protocolo")
		return finish(progress.FileIdentified, "Documento identificado (fora do protocolo de extração)", "")

	default:
		return failed("classification", "Tipo de documento não reconhecido; classifique manualmente", nil)
	}
}

// recordExtractionFailure keeps why an extractor failed (the parsers' errors
// are templated: no patient data).
func recordExtractionFailure(analysis map[string]any, file UploadedFile, examType, eye string, cause error) {
	appendDiagnostic(analysis, map[string]any{
		"file_sha256": file.Metadata.SHA256, "exam_type": examType, "eye": eye, "field": "document",
		"status": "unreadable", "stage": "extraction", "error": cause.Error(),
	})
}

func extractEyeSuite(executionContext context.Context, file UploadedFile, analysis map[string]any) error {
	bundle, errorValue := eyesuite.ExtractPDF(executionContext, file.Data)
	if errorValue != nil {
		return errorValue
	}
	return writeFile(analysis, file, func(fieldHints) error {
		mergeEyeSuiteResult(analysis, file, bundle)
		return nil
	})
}

// mergeEyeSuiteResult replaces the whole iol_calculation exam.
func mergeEyeSuiteResult(analysis map[string]any, file UploadedFile, bundle eyesuite.Result) {
	setExam(analysis, examtype.IOLCalculation, file.Metadata.Filename, bundle.Exam)
	if bundle.Identity != nil {
		mergeLocalPatientIdentity(analysis, identityReading(file.Metadata.Filename, bundle.Identity.FullName, bundle.Identity.BirthDateRaw, bundle.Identity.TimestampRaw, examSpecs[examtype.IOLCalculation].dateOrder))
	}
}

func extractRetinography(executionContext context.Context, file UploadedFile, analysis map[string]any) error {
	result, errorValue := retinography.Extract(executionContext, file.Data)
	if errorValue != nil {
		return errorValue
	}
	return writeFile(analysis, file, func(fieldHints) error {
		return mergeRetinographyResult(analysis, file, result)
	})
}

// mergeRetinographyResult writes one retina photo (one eye) into the exam.
func mergeRetinographyResult(analysis map[string]any, file UploadedFile, result retinography.Result) error {
	if result.Mode == "Cornea" {
		return errAnteriorSegmentPhoto
	}
	if result.Eye != "OD" && result.Eye != "OS" {
		return errors.New("retinografia: lateralidade OCR inválida")
	}
	exam := ensureExam(analysis, examtype.Retinography)
	if existing, _ := exam["id"].(string); strings.TrimSpace(existing) != "" && !strings.EqualFold(strings.TrimSpace(existing), strings.TrimSpace(result.PatientID)) {
		return errors.New("retinografia: divergência de identidade entre imagens")
	}
	exam["id"] = result.PatientID
	exam["device_or_mode"] = result.Mode
	eyes := ensureEyes(exam)
	resultEyes, _ := result.Exam["eyes"].(map[string]any)
	eyePayload, _ := resultEyes[result.Eye].(map[string]any)
	if eyePayload == nil {
		return fmt.Errorf("retinografia: payload OCR do olho %s ausente", result.Eye)
	}
	eyes[result.Eye] = eyePayload
	addSource(exam, file.Metadata.Filename)
	entry := localIdentityEntry(file.Metadata.Filename)
	entry["nome_lido"], entry["timestamp_lido"] = result.PatientID, result.ExamDateTime
	mergeLocalPatientIdentity(analysis, entry)
	return nil
}

func extractSpecular(executionContext context.Context, file UploadedFile, analysis map[string]any) error {
	result, errorValue := specularmicroscopy.Extract(executionContext, file.Data)
	if errorValue != nil {
		return errorValue
	}
	return writeFile(analysis, file, func(fieldHints) error {
		return mergeSpecularResult(analysis, file, result)
	})
}

// mergeSpecularResult replaces the whole specular_microscopy exam.
func mergeSpecularResult(analysis map[string]any, file UploadedFile, result specularmicroscopy.Result) error {
	if eyes, _ := result.Exam["eyes"].(map[string]any); len(eyes) == 0 {
		return errors.New("microscopia especular: nenhum olho extraído")
	}
	setExam(analysis, examtype.Specular, file.Metadata.Filename, result.Exam)
	if result.ExamDateTime != "" {
		entry := localIdentityEntry(file.Metadata.Filename)
		entry["timestamp_lido"] = result.ExamDateTime
		appendIdentity(analysis, entry)
	}
	return nil
}

func extractRefractometry(executionContext context.Context, file UploadedFile, analysis map[string]any) error {
	read := refractometry.ExtractImage
	if file.Metadata.ContentType == "application/pdf" {
		read = refractometry.ExtractPDF
	}
	exam, errorValue := read(executionContext, file.Data)
	if errorValue != nil {
		return errorValue
	}
	return writeFile(analysis, file, func(fieldHints) error {
		setExam(analysis, examtype.Refractometry, file.Metadata.Filename, exam)
		if timestamp, _ := exam["exam_datetime"].(string); timestamp != "" {
			entry := localIdentityEntry(file.Metadata.Filename)
			entry["timestamp_lido"] = timestamp
			appendIdentity(analysis, entry)
		}
		return nil
	})
}

// resolveLocalClassification returns the contract exam type and eye of a
// file. The declared classification is a hint; the device recognised on the
// content decides, and a disagreement is recorded as a classification
// diagnostic. Only PDFs are inspected: every file arrives classified
// (readAnalyzeRequest), and an image would cost an extra OCR pass.
func resolveLocalClassification(executionContext context.Context, file UploadedFile, analysis map[string]any) (string, string) {
	examType, eye := file.Metadata.ExamType, file.Metadata.Eye
	if file.Metadata.ContentType != "application/pdf" {
		return examType, eye
	}
	byContent, _, errorValue := classification.ClassifyContentEye(executionContext, file.Metadata.ContentType, file.Data)
	if errorValue != nil {
		log.Printf("intake: content classification of %.8s failed, declared type kept: %v", file.Metadata.SHA256, errorValue)
	}
	if byContent != "" && byContent != examType {
		appendDiagnostic(analysis, map[string]any{
			"file_sha256": file.Metadata.SHA256, "exam_type": byContent, "eye": eye, "field": "exam_type",
			"status": "conflicting", "stage": "classification", "strategy": "device_title",
			"error": "tipo informado diverge do conteúdo do documento",
		})
		examType = byContent
	}
	return examType, eye
}

// startAuditFile opens the intake_runs per-file entry of file.
func startAuditFile(executionContext context.Context, file UploadedFile) {
	progressTracking.From(executionContext).StartFile(progressTracking.File{
		Filename: file.Metadata.Filename, SHA256: file.Metadata.SHA256, ContentType: file.Metadata.ContentType,
		Size: file.Metadata.Size, ExamType: file.Metadata.ExamType, Eye: file.Metadata.Eye,
	})
}
