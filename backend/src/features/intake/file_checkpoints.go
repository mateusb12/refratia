package intake

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"refratia/backend/src/features/fileIdentification/classification"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/profiling"
	progress "refratia/backend/src/shared/progress"
)

// fileCheckpointVersion keys every checkpoint object. Bump it whenever an
// extractor's output changes: older checkpoints then miss and the document is
// extracted again.
const fileCheckpointVersion = "v11"

// checkpointer stores every upload and every complete extraction result by
// the document's SHA-256, and reuses a stored result instead of extracting
// the same document again.
type checkpointer struct {
	storage *fileStorage.Repository
	force   bool // extract every file again
	// reusable, when set, are the only SHA-256 whose stored result may be
	// reused (the operator's choice); every other file is extracted. Nil:
	// every file may reuse its result.
	reusable map[string]bool
}

// extractionStart is the analysis as it was before a file's extraction, so its
// checkpoint holds only what that extraction wrote.
type extractionStart struct {
	eyes            map[string]string // snapshotEyes
	identityEntries int               // len(verificacao_identidade)
}

func snapshotExtraction(analysis map[string]any) extractionStart {
	entries, _ := analysis["verificacao_identidade"].([]any)
	return extractionStart{snapshotEyes(analysis), len(entries)}
}

// errCheckpointConflict: the checkpoint disagrees with the batch's identity;
// the file is extracted instead, as if it had no checkpoint.
var errCheckpointConflict = errors.New("checkpoint identity conflict")

type processedFileCheckpoint struct {
	ProcessorVersion string    `json:"processorVersion"`
	SHA256           string    `json:"sha256"`
	Filename         string    `json:"filename"`
	ContentType      string    `json:"contentType"`
	Size             int64     `json:"size"`
	ProcessedAt      time.Time `json:"processedAt"`
	// Contract exam key and eye the result was extracted and checked as.
	ExamType string `json:"examType"`
	Eye      string `json:"eye"`
	// The pre-OCR classification inputs (declared type/eye, else the
	// filename's). Content classification is a function of the bytes, so the
	// SHA-256 already covers it.
	HintExamType string         `json:"hintExamType"`
	HintEye      string         `json:"hintEye"`
	Analysis     map[string]any `json:"analysis"`
}

func validFileCheckpointSHA256(value string) bool {
	decoded, errorValue := hex.DecodeString(value)
	return errorValue == nil && len(decoded) == 32
}

func uploadedFileCheckpointObjectKey(sha256Value string) string {
	return caselayout.CheckpointKey(fileCheckpointVersion, sha256Value, "source")
}

func processedFileCheckpointObjectKey(sha256Value string) string {
	return caselayout.CheckpointKey(fileCheckpointVersion, sha256Value, "result.json")
}

// usable loads the stored result of sha256Value and reports why it cannot be
// reused for a document declared as examType/eye ("not_found", "version",
// "unreadable", "classification_inputs", "incomplete"; "" when it can). The
// analysis and POST /api/file-checkpoints/check both apply it, so "processed"
// always means the result will be reused.
func (checkpoints *checkpointer) usable(executionContext context.Context, sha256Value, examType, eye string) (processedFileCheckpoint, string, error) {
	checkpoint, miss, errorValue := checkpoints.load(executionContext, sha256Value)
	switch {
	case errorValue != nil || miss != "":
	case checkpoint.HintExamType != examType || checkpoint.HintEye != eye:
		miss = "classification_inputs"
	case !fileCheckpointResultIsComplete(checkpoint.Analysis, checkpoint.ExamType, checkpoint.Eye, checkpoint.SHA256):
		miss = "incomplete"
	}
	return checkpoint, miss, errorValue
}

// reuse merges file's stored result into analysis when it may and can be
// reused, and returns its outcome. Otherwise it reports why the file must be
// extracted ("forced", "selected", a usable miss, "identity_conflict") and
// stores the upload first. Only a storage failure is an error.
func (checkpoints *checkpointer) reuse(executionContext context.Context, file UploadedFile, analysis map[string]any) (*fileOutcome, string, error) {
	var miss string
	switch {
	case checkpoints.force:
		miss = "forced"
	case checkpoints.reusable != nil && !checkpoints.reusable[file.Metadata.SHA256]:
		miss = "selected"
	default:
		checkpoint, usableMiss, errorValue := checkpoints.usable(executionContext, file.Metadata.SHA256, file.Metadata.ExamType, file.Metadata.Eye)
		if errorValue != nil {
			return nil, "", fmt.Errorf("não foi possível consultar resultado anterior de %s: %w", file.Metadata.Filename, errorValue)
		}
		if miss = usableMiss; miss != "" {
			break
		}
		reused := cloneJSON(checkpoint.Analysis)
		if checkpoint.Filename != file.Metadata.Filename {
			renameCheckpointFilenameReferences(reused, checkpoint.Filename, file.Metadata.Filename)
		}
		merged, errorValue := mergeFileCheckpointAnalysis(analysis, reused)
		switch {
		case errors.Is(errorValue, errCheckpointConflict):
			miss = "identity_conflict"
		case errorValue != nil:
			return nil, "", errorValue
		default:
			clear(analysis)
			for key, value := range merged {
				analysis[key] = value
			}
			progress.Report(executionContext, 100, "checkpoint", "Resultado anterior reutilizado")
			return &fileOutcome{
				examType: checkpoint.ExamType, eye: checkpoint.Eye, status: progress.FileExtracted, reused: true,
				message: "Resultado reutilizado; OCR não executado", partial: "Resultado anterior reutilizado",
			}, "", nil
		}
	}
	return nil, miss, checkpoints.saveSource(executionContext, file)
}

// save stores file's result when it is a complete extraction attributable to
// the file alone. It returns why it did (not) ("saved", "status_<status>",
// "incomplete", "unattributable").
func (checkpoints *checkpointer) save(executionContext context.Context, file UploadedFile, outcome fileOutcome, analysis map[string]any, start extractionStart) (string, error) {
	if outcome.status != progress.FileExtracted {
		return "status_" + outcome.status, nil
	}
	if !fileCheckpointResultIsComplete(analysis, outcome.examType, outcome.eye, file.Metadata.SHA256) {
		return "incomplete", nil
	}
	checkpointAnalysis := buildAnalysisForFileCheckpoint(analysis, file, outcome.examType, outcome.eye, start.eyes, start.identityEntries)
	if checkpointAnalysis == nil {
		return "unattributable", nil
	}
	checkpoint := processedFileCheckpoint{
		ProcessorVersion: fileCheckpointVersion, SHA256: file.Metadata.SHA256, Filename: file.Metadata.Filename,
		ContentType: file.Metadata.ContentType, Size: file.Metadata.Size, ProcessedAt: time.Now().UTC(),
		ExamType: outcome.examType, Eye: outcome.eye, HintExamType: file.Metadata.ExamType, HintEye: file.Metadata.Eye, Analysis: checkpointAnalysis,
	}
	defer profiling.Start(executionContext, "checkpoint.save_result").End(nil)
	encoded, errorValue := json.MarshalIndent(checkpoint, "", "  ")
	if errorValue != nil {
		return "saved", fmt.Errorf("não foi possível serializar checkpoint: %w", errorValue)
	}
	if errorValue := checkpoints.storage.Put(executionContext, processedFileCheckpointObjectKey(checkpoint.SHA256), encoded, "application/json"); errorValue != nil {
		return "saved", fmt.Errorf("não foi possível persistir o resultado de %s: %w", checkpoint.Filename, errorValue)
	}
	return "saved", nil
}

func (checkpoints *checkpointer) sourceSaved(executionContext context.Context, sha256Value string) (bool, error) {
	_, errorValue := checkpoints.storage.Head(executionContext, uploadedFileCheckpointObjectKey(sha256Value))
	if fileStorage.IsNotFound(errorValue) {
		return false, nil
	}
	return errorValue == nil, errorValue
}

func (checkpoints *checkpointer) saveSource(executionContext context.Context, file UploadedFile) error {
	defer profiling.Start(executionContext, "checkpoint.save_source").End(nil)
	saved, errorValue := checkpoints.sourceSaved(executionContext, file.Metadata.SHA256)
	if errorValue != nil {
		return fmt.Errorf("não foi possível verificar se %s já estava salvo: %w", file.Metadata.Filename, errorValue)
	}
	if saved {
		return nil
	}
	if errorValue := checkpoints.storage.Put(executionContext, uploadedFileCheckpointObjectKey(file.Metadata.SHA256), file.Data, file.Metadata.ContentType); errorValue != nil {
		return fmt.Errorf("não foi possível salvar %s antes do processamento: %w", file.Metadata.Filename, errorValue)
	}
	return nil
}

// load returns the checkpoint, or the reason it can't be used ("not_found",
// "version", "unreadable"). Only a storage failure is an error: a corrupt or
// foreign checkpoint is a miss and the file is extracted.
func (checkpoints *checkpointer) load(executionContext context.Context, sha256Value string) (processedFileCheckpoint, string, error) {
	defer profiling.Start(executionContext, "checkpoint.load_result").End(nil)
	object, errorValue := checkpoints.storage.Get(executionContext, processedFileCheckpointObjectKey(sha256Value))
	if fileStorage.IsNotFound(errorValue) {
		return processedFileCheckpoint{}, "not_found", nil
	}
	if errorValue != nil {
		return processedFileCheckpoint{}, "", errorValue
	}
	defer object.Body.Close()
	var checkpoint processedFileCheckpoint
	decodeError := json.NewDecoder(io.LimitReader(object.Body, caselayout.MaxAnalysisSize+(1<<20))).Decode(&checkpoint)
	switch {
	case decodeError != nil, checkpoint.SHA256 != sha256Value, checkpoint.Analysis == nil:
		return processedFileCheckpoint{}, "unreadable", nil
	case checkpoint.ProcessorVersion != fileCheckpointVersion:
		return processedFileCheckpoint{}, "version", nil
	}
	return checkpoint, "", nil
}

// fileCheckpointResultIsComplete: the exam holds every field the file's
// declared eyes need (examSpec.fileEyes). fileSHA256 is the document the
// result belongs to: a Pentacam TKC is complete when absent only as this
// document's printed dash.
func fileCheckpointResultIsComplete(analysis map[string]any, examType, eye, fileSHA256 string) bool {
	spec, known := examSpecs[examType]
	exam := examOf(analysis, examType)
	if !known || spec.fileEyes == nil || exam == nil {
		return false
	}
	eyes := spec.fileEyes(eye)
	for _, eyeName := range eyes {
		gaps := spec.eyeGaps(exam, eyeName)
		if examType == examtype.Pentacam {
			gaps = slices.DeleteFunc(gaps, func(gap string) bool {
				return gap == pentacamTKCGap(eyeName) && pentacamTKCPrintedDash(analysis, fileSHA256, eyeName)
			})
		}
		if len(gaps) > 0 {
			return false
		}
	}
	return len(eyes) > 0
}

// pentacamTKCPrintedDash reports whether the document fileSHA256 recorded, for
// eye, a TKC observed as not applicable: the printed dash (recognition stage;
// a region not_applicable means the screen was absent, not read).
func pentacamTKCPrintedDash(analysis map[string]any, fileSHA256, eye string) bool {
	diagnostics, _ := analysis["extraction_diagnostics"].([]any)
	for _, rawDiagnostic := range diagnostics {
		diagnostic, _ := rawDiagnostic.(map[string]any)
		if fileSHA256 != "" && diagnostic["file_sha256"] == fileSHA256 &&
			diagnostic["exam_type"] == examtype.Pentacam && diagnostic["eye"] == eye &&
			diagnostic["field"] == "tkc" && diagnostic["status"] == "not_applicable" && diagnostic["stage"] == "recognition" {
			return true
		}
	}
	return false
}

// identityEntriesForCheckpointFile returns the identity readings this file's
// extraction appended (entries past before). ok is false when an earlier file
// of the batch already left a reading under the same filename: the writers
// then skip theirs, and attribution by name is ambiguous.
func identityEntriesForCheckpointFile(analysis map[string]any, filename string, before int) (result []any, ok bool) {
	entries, _ := analysis["verificacao_identidade"].([]any)
	for index, rawEntry := range entries {
		entry, _ := rawEntry.(map[string]any)
		if source, _ := entry["source"].(string); source != filename {
			continue
		}
		if index < before {
			return nil, false
		}
		result = append(result, cloneJSON(entry))
	}
	return result, true
}

// buildAnalysisForFileCheckpoint extracts from the batch analysis what this
// file's extraction wrote (nil when that can't be told apart): its exam, only
// the eyes it changed, its field diagnostics and identity readings. The
// source_files and envelope metadata are filled after extraction
// (enrichSourceFiles), so a checkpoint carrying them would change Merge's
// re-upload grouping and the analysis date.
func buildAnalysisForFileCheckpoint(analysis map[string]any, file UploadedFile, examKey, eye string, eyesBefore map[string]string, identityBefore int) map[string]any {
	identityEntries, attributable := identityEntriesForCheckpointFile(analysis, file.Metadata.Filename, identityBefore)
	rawExam := examOf(analysis, examKey)
	if !attributable || rawExam == nil {
		return nil
	}
	checkpointExam := cloneJSON(rawExam)
	after := snapshotEyes(analysis)
	if examSpecs[examKey].wholeExam {
		// The whole-exam writer leaves the exam holding this file alone.
		if sources, _ := rawExam["source"].([]any); len(sources) != 1 || sources[0] != file.Metadata.Filename {
			return nil
		}
		// An eye equal to the previous file's got no field diagnostics here
		// (validateTouchedEyes); alone it would: not checkpointed.
		eyes, _ := checkpointExam["eyes"].(map[string]any)
		for eyeName := range eyes {
			if eyeKey := examKey + "/" + eyeName; eyesBefore[eyeKey] == after[eyeKey] {
				return nil
			}
		}
	} else if eyes, hasEyes := checkpointExam["eyes"].(map[string]any); hasEyes {
		// The shared exam also holds what other files extracted: keep only
		// the eyes this file changed, and only its declared eye.
		kept := map[string]any{}
		for eyeName, payload := range eyes {
			eyeKey := examKey + "/" + eyeName
			if eyesBefore[eyeKey] == after[eyeKey] || (eye == "OD" || eye == "OS") && eyeName != eye {
				continue
			}
			kept[eyeName] = payload
		}
		if len(kept) == 0 {
			return nil
		}
		checkpointExam["eyes"] = kept
	}
	checkpointExam["source"] = []any{file.Metadata.Filename}
	checkpointAnalysis := map[string]any{"exams": map[string]any{examKey: checkpointExam}}

	// The file's field diagnostics travel with its result: the preview and the
	// run audit read them per file_sha256.
	diagnostics, _ := analysis["extraction_diagnostics"].([]any)
	fileDiagnostics := []any{}
	for _, rawDiagnostic := range diagnostics {
		if diagnostic, _ := rawDiagnostic.(map[string]any); diagnostic["file_sha256"] == file.Metadata.SHA256 {
			fileDiagnostics = append(fileDiagnostics, cloneJSON(diagnostic))
		}
	}
	if len(fileDiagnostics) > 0 {
		checkpointAnalysis["extraction_diagnostics"] = fileDiagnostics
	}
	if len(identityEntries) > 0 {
		checkpointAnalysis["verificacao_identidade"] = identityEntries
	}
	// The batch's patient is every file's evidence. A file contributes only
	// the name it read: the identity writers fill an empty full_name with it
	// (birth_date is derived from the readings).
	for _, rawEntry := range identityEntries {
		if name, found := rawEntry.(map[string]any)["nome_lido"]; found {
			checkpointAnalysis["patient"] = map[string]any{"full_name": name}
			break
		}
	}
	return checkpointAnalysis
}

// mergeFileCheckpointAnalysis applies a checkpoint to the batch analysis the
// way the extractors write: errCheckpointConflict when its identity or exam
// id disagrees with the batch.
func mergeFileCheckpointAnalysis(currentAnalysis, checkpointAnalysis map[string]any) (map[string]any, error) {
	_, currentIdentifiable := patientfeature.Identity(currentAnalysis)
	_, checkpointIdentifiable := patientfeature.Identity(checkpointAnalysis)
	if currentIdentifiable && checkpointIdentifiable && !patientfeature.SameIdentity(currentAnalysis, checkpointAnalysis) {
		return nil, errCheckpointConflict
	}

	// An exam id the batch already holds must match (the retina extractor
	// rejects a photo of another id).
	currentExams, _ := currentAnalysis["exams"].(map[string]any)
	checkpointExams, _ := checkpointAnalysis["exams"].(map[string]any)
	for examKey, rawExam := range checkpointExams {
		checkpointID, _ := rawExam.(map[string]any)["id"].(string)
		currentID, _ := examOf(currentAnalysis, examKey)["id"].(string)
		if strings.TrimSpace(currentID) != "" && strings.TrimSpace(checkpointID) != "" &&
			!strings.EqualFold(strings.TrimSpace(currentID), strings.TrimSpace(checkpointID)) {
			return nil, errCheckpointConflict
		}
	}

	// Merge takes only the per-eye exams; whole-exam writers replace theirs,
	// and the patient and the per-file lists are applied below the way the
	// extractors write them.
	perEyeExams := map[string]any{}
	for examKey, exam := range checkpointExams {
		if !examSpecs[examKey].wholeExam {
			perEyeExams[examKey] = exam
		}
	}
	mergedAnalysis := patientfeature.Merge(currentAnalysis, map[string]any{"exams": perEyeExams})

	// Merge always writes source_files; extraction leaves it to
	// enrichSourceFiles, so keep the fresh shape.
	if sources, _ := mergedAnalysis["source_files"].([]any); len(sources) == 0 {
		if _, had := currentAnalysis["source_files"]; !had {
			delete(mergedAnalysis, "source_files")
		}
	}

	// Extractors append their file to exam.source; Merge replaces it.
	mergedExams, _ := mergedAnalysis["exams"].(map[string]any)
	for examKey, exam := range checkpointExams {
		if examSpecs[examKey].wholeExam {
			mergedExams[examKey] = cloneJSON(exam)
		}
	}
	for examKey := range perEyeExams {
		currentExam, _ := currentExams[examKey].(map[string]any)
		mergedExam, _ := mergedExams[examKey].(map[string]any)
		if currentExam == nil || mergedExam == nil {
			continue
		}
		sources, _ := cloneJSON(currentExam["source"]).([]any)
		checkpointSources, _ := checkpointExams[examKey].(map[string]any)["source"].([]any)
		for _, source := range checkpointSources {
			if !slices.Contains(sources, source) {
				sources = append(sources, source)
			}
		}
		mergedExam["source"] = sources
	}

	// Per-file evidence lists accumulate across files; Merge would replace them.
	for _, listKey := range []string{"verificacao_identidade", "extraction_diagnostics"} {
		currentEntries, _ := currentAnalysis[listKey].([]any)
		checkpointEntries, _ := checkpointAnalysis[listKey].([]any)
		if len(currentEntries)+len(checkpointEntries) > 0 {
			mergedAnalysis[listKey] = append(cloneJSON(currentEntries), cloneJSON(checkpointEntries)...)
		}
	}

	if checkpointPatient, found := checkpointAnalysis["patient"].(map[string]any); found {
		adoptPatientIdentity(mergedAnalysis, checkpointPatient["full_name"])
	}
	return mergedAnalysis, nil
}

// renameCheckpointFilenameReferences points the strings naming previous (or a
// path ending in it) at current: the same document uploaded under another name.
func renameCheckpointFilenameReferences(value any, previous, current string) {
	rename := func(child any) (string, bool) {
		text, isText := child.(string)
		return current, isText && (text == previous || filepath.Base(text) == previous)
	}
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if renamed, ok := rename(child); ok {
				typed[key] = renamed
			} else if _, isText := child.(string); !isText {
				renameCheckpointFilenameReferences(child, previous, current)
			}
		}
	case []any:
		for index, child := range typed {
			if renamed, ok := rename(child); ok {
				typed[index] = renamed
			} else if _, isText := child.(string); !isText {
				renameCheckpointFilenameReferences(child, previous, current)
			}
		}
	}
}

// cloneJSON deep-copies a JSON-shaped value through a JSON round trip, which
// also gives it the shape a stored checkpoint decodes to.
func cloneJSON[T any](value T) T {
	encoded, errorValue := json.Marshal(value)
	if errorValue != nil {
		return value
	}
	var clone T
	if json.Unmarshal(encoded, &clone) != nil {
		return value
	}
	return clone
}

type fileCheckpointLookupResult struct {
	Filename        string   `json:"filename"`
	SHA256          string   `json:"sha256"`
	Status          string   `json:"status"`
	ExamType        string   `json:"examType,omitempty"`
	Eye             string   `json:"eye,omitempty"`
	ExtractedFields []string `json:"extractedFields,omitempty"`
}

// CheckFileCheckpoints: POST /api/file-checkpoints/check. Per file, under
// the same rule as the analysis (checkpointer.usable):
// "processed" (a reusable result with fields), "saved" (the upload, or a
// result without fields, is stored) or "new".
func (handler Handler) CheckFileCheckpoints(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, 256<<10)
	var lookupRequest struct {
		Files []struct {
			Filename string `json:"filename"`
			SHA256   string `json:"sha256"`
		} `json:"files"`
		// The analyze form's classifications: the reuse rule depends on them.
		Classifications json.RawMessage `json:"classifications"`
	}
	if json.NewDecoder(request.Body).Decode(&lookupRequest) != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "consulta de arquivos inválida")
		return
	}
	declared, errorValue := classification.ParseClassifications([]string{string(lookupRequest.Classifications)})
	if errorValue != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "classificação de arquivos inválida")
		return
	}
	if len(lookupRequest.Files) == 0 || len(lookupRequest.Files) > progress.CheckpointBatchLimit {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, fmt.Sprintf("envie entre 1 e %d arquivos", progress.CheckpointBatchLimit))
		return
	}

	checkpoints := checkpointer{storage: handler.Storage}
	results := make([]fileCheckpointLookupResult, 0, len(lookupRequest.Files))
	for _, file := range lookupRequest.Files {
		if !validFileCheckpointSHA256(file.SHA256) {
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "SHA-256 inválido")
			return
		}
		examType, eye := declaredClassification(declared, file.SHA256, file.Filename)
		result := fileCheckpointLookupResult{Filename: file.Filename, SHA256: file.SHA256, ExamType: examType, Eye: eye}

		checkpoint, miss, errorValue := checkpoints.usable(request.Context(), file.SHA256, examType, eye)
		if errorValue != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível consultar os resultados salvos")
			return
		}
		if miss == "" {
			result.ExamType, result.Eye = checkpoint.ExamType, checkpoint.Eye
			result.ExtractedFields = checkpointExtractedFields(checkpoint.Analysis, result.ExamType)
			result.Status = progress.CheckpointProcessed
			if len(result.ExtractedFields) == 0 {
				result.Status = progress.CheckpointSaved
			}
			results = append(results, result)
			continue
		}

		saved, errorValue := checkpoints.sourceSaved(request.Context(), file.SHA256)
		if errorValue != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível consultar os arquivos salvos")
			return
		}
		result.Status = progress.CheckpointNew
		if saved {
			result.Status = progress.CheckpointSaved
		}
		results = append(results, result)
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"processorVersion": fileCheckpointVersion, "files": results})
}

// checkpointExtractedFields lists the dotted paths of the exam's non-empty values.
func checkpointExtractedFields(analysis map[string]any, examType string) []string {
	exam := examOf(analysis, examType)
	if exam == nil {
		return nil
	}
	fields := make([]string, 0)
	var walk func(map[string]any, []string)
	walk = func(values map[string]any, path []string) {
		for key, value := range values {
			if key == "source" || value == nil {
				continue
			}
			childPath := append(append([]string{}, path...), key)
			switch child := value.(type) {
			case map[string]any:
				walk(child, childPath)
			case string:
				if strings.TrimSpace(child) != "" {
					fields = append(fields, strings.Join(childPath, "."))
				}
			case float64, float32, int, int64, json.Number, bool:
				fields = append(fields, strings.Join(childPath, "."))
			}
		}
	}
	walk(exam, nil)
	sort.Strings(fields)
	return fields
}
