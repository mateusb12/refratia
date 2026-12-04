package intake

import (
	"context"

	"refratia/backend/src/shared/config"
	progress "refratia/backend/src/shared/progress"
)

// extractPatient runs the OCR engine: the local extractors, then the optional
// OpenAI fallback for what they left missing.
func extractPatient(executionContext context.Context, files []UploadedFile, openAI config.OpenAI, checkpoints *checkpointer) (map[string]any, error) {
	progress.Report(executionContext, 0, "ocr", "Iniciando OCR determinístico")
	analysis, errorValue := extractPatientLocal(progress.WithRange(executionContext, 0, 82), files, checkpoints)
	if errorValue != nil {
		return nil, errorValue
	}
	progress.Report(executionContext, 83, "validation", "Validando contratos dos exames")
	if errorValue := applyOpenAIFallback(executionContext, openAI, analysis, files); errorValue != nil {
		return nil, errorValue
	}
	progress.Report(executionContext, 99, "consolidation", "Consolidando fontes e evidências")
	enrichSourceFiles(analysis, files)
	progress.Report(executionContext, 100, "consolidation", "Extração concluída")
	return analysis, nil
}
