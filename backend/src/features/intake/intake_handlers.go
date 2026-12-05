package intake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"gorm.io/gorm"

	"refratia/backend/src/features/fileIdentification/classification"
	"refratia/backend/src/features/intake/progressTracking"
	"refratia/backend/src/features/persistence/cases"
	"refratia/backend/src/features/persistence/exams"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/parallelwork"
	"refratia/backend/src/shared/profiling"
	progress "refratia/backend/src/shared/progress"
)

type storedIntake struct {
	CreatedAt time.Time      `json:"createdAt"`
	Files     []FileMetadata `json:"files"`
	Analysis  map[string]any `json:"analysis"`
}

// Handler serves the intake routes that need SQL or storage.
type Handler struct {
	Database *gorm.DB
	Storage  *fileStorage.Repository
	OpenAI   config.OpenAI
	Claude   config.Claude
}

type intakeError struct {
	status  int
	message string
	body    map[string]any // optional structured response (409 identity_review_required)
}

// identityDecision answers an identity_review_required (409): merge into the
// candidate patient ("existing" + caseId) or knowingly create another ("new").
type identityDecision struct {
	Action string `json:"action"`
	CaseID string `json:"caseId"`
}

// inspectWorkers bounds how many uploads one inspect request reads at once.
// ponytail: fixed 3 like the Pentacam render fan-out; leaves engines for other requests.
const inspectWorkers = 3

func InspectIntakeHandler(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	files, ok := ReadUploads(responseWriter, request)
	if !ok {
		return
	}
	defer request.MultipartForm.RemoveAll()

	audit := progressTracking.From(request.Context())
	// Files are independent, so they are inspected in parallel; results and
	// audit entries keep upload order. Audit durations therefore include the
	// wait for a free worker.
	indexes := make([]int, len(files))
	for index, file := range files {
		indexes[index] = index
		startAuditFile(request.Context(), file)
	}
	result, inspectError := parallelwork.Map(request.Context(), indexes, inspectWorkers, func(workContext context.Context, index int) (classification.FileInspection, error) {
		file := files[index]
		docContext := profiling.WithDoc(workContext, index)
		classifySpan := profiling.Start(docContext, "classify").Set("content_type", file.Metadata.ContentType).Set("bytes", file.Metadata.Size)
		inspection := classification.InspectFile(docContext, classification.File{
			Filename:    file.Metadata.Filename,
			SHA256:      file.Metadata.SHA256,
			ContentType: file.Metadata.ContentType,
			Size:        file.Metadata.Size,
			Data:        file.Data,
		})
		classifySpan.Set("exam_type", inspection.RecognizedExamType).Set("pages", inspection.Pages).End(nil)
		audit.FinishFile(file.Metadata.Filename, func(entry *progressTracking.File) {
			entry.ExamType, entry.Eye, entry.Pages = inspection.RecognizedExamType, inspection.RecognizedEye, inspection.Pages
			entry.Outcome = "unrecognized"
			if inspection.RecognizedExamType != "" {
				entry.Outcome = "recognized"
			}
		})
		return inspection, nil
	})
	if inspectError != nil { // only a canceled request: InspectFile never fails
		audit.Fail(0, inspectError.Error()) // the client is gone; record it instead of a 200 nobody reads
		return
	}

	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"files": result})
}

// analyzeRequest is a validated POST /api/intakes/analyze.
type analyzeRequest struct {
	files []UploadedFile
	// reusable: the SHA-256 whose stored result may be reused (nil: all).
	reusable      map[string]bool
	force         bool
	engine        string // "ocr" or "claude"
	phase         string // claude only: "identity", "anonymize" or "" (extract)
	localIdentity LocalIdentity
	claudeStatus  ClaudeVisionStatus
}

func (handler Handler) AnalyzeIntake(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	phases := profiling.StartPhases(request.Context(), "analyze")
	defer phases.End()
	phases.Next("read_uploads")

	files, ok := ReadUploads(responseWriter, request)
	if !ok {
		return
	}
	defer request.MultipartForm.RemoveAll()
	input, inputError := handler.readAnalyzeRequest(request, files)
	if inputError != nil {
		httpresponse.WriteError(responseWriter, inputError.status, inputError.message)
		return
	}

	requestContext := request.Context()
	var stream *progressTracking.Stream
	if request.URL.Query().Get("stream") == "1" {
		var ok bool
		if stream, ok = progressTracking.NewStream(responseWriter); !ok {
			httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "stream de progresso indisponível")
			return
		}
		requestContext = progress.WithReporter(requestContext, stream.Emit)
		stream.Attach(progressTracking.From(requestContext)) // no-op unless a detached analyze run
		progress.Report(requestContext, 4, "upload", "Arquivos recebidos")
	}
	fail := func(failure *intakeError) {
		if stream != nil {
			progressTracking.From(requestContext).Fail(failure.status, failure.message)
			stream.WriteError(failure.status, failure.message)
			return
		}
		httpresponse.WriteError(responseWriter, failure.status, failure.message)
	}
	respond := func(payload any) {
		if stream != nil {
			stream.WriteResult(payload)
			return
		}
		httpresponse.WriteJSON(responseWriter, http.StatusOK, payload)
	}
	client := handler.Storage

	phases.Next("cleanup_drafts")
	cleanupExpiredDrafts(requestContext, client)

	var payload map[string]any
	var failure *intakeError
	switch input.phase {
	case "identity":
		payload, failure = claudeIdentityPhase(requestContext, input.files)
	case "anonymize":
		payload, failure = claudeAnonymizePhase(requestContext, client, input.files, input.localIdentity)
	default:
		payload, failure = handler.analyze(requestContext, request, input, phases)
	}
	if failure != nil {
		fail(failure)
		return
	}
	phases.Next("write_result")
	respond(payload)
}

// declaredClassification is a file's exam and eye before any OCR: the
// operator's classification, else its filename's.
func declaredClassification(declared map[string]classification.Classification, sha256Value, filename string) (string, string) {
	if chosen, ok := declared[sha256Value]; ok {
		return chosen.ExamType, chosen.Eye
	}
	examType, eye, _ := examtype.FromFilename(filename)
	return examType, eye
}

// readReusable reads "reuseFiles", the SHA-256 the operator lets reuse a
// stored result (every other file is extracted; absent: all may reuse).
func readReusable(form map[string][]string) (map[string]bool, *intakeError) {
	read := func(field string) (map[string]bool, bool) {
		raw := form[field]
		if len(raw) == 0 {
			return nil, true
		}
		var sha256Values []string
		if json.Unmarshal([]byte(raw[0]), &sha256Values) != nil {
			return nil, false
		}
		set := make(map[string]bool, len(sha256Values))
		for _, sha256Value := range sha256Values {
			set[sha256Value] = true
		}
		return set, true
	}
	invalid := &intakeError{status: http.StatusBadRequest, message: "seleção de reaproveitamento inválida"}
	reuse, ok := read("reuseFiles")
	if !ok {
		return nil, invalid
	}
	return reuse, nil
}

// readAnalyzeRequest reads the uploads and their classification (the
// operator's, else the canonical filename's: every file must end with an
// exam and an eye) and the engine options.
func (handler Handler) readAnalyzeRequest(request *http.Request, files []UploadedFile) (analyzeRequest, *intakeError) {
	input := analyzeRequest{force: request.URL.Query().Get("force") == "1"}
	var inputError *intakeError
	classifications, errorValue := classification.ParseClassifications(request.MultipartForm.Value["classifications"])
	if errorValue != nil {
		return input, &intakeError{status: http.StatusBadRequest, message: "classificação de arquivos inválida"}
	}
	if input.reusable, inputError = readReusable(request.MultipartForm.Value); inputError != nil {
		return input, inputError
	}

	unclassified := []string{}
	for index := range files {
		metadata := &files[index].Metadata
		metadata.ExamType, metadata.Eye = declaredClassification(classifications, metadata.SHA256, metadata.Filename)
		if metadata.ExamType == "" || metadata.Eye == "" {
			unclassified = append(unclassified, metadata.Filename)
		}
	}
	if len(unclassified) > 0 {
		return input, &intakeError{status: http.StatusUnprocessableEntity, message: "classifique exame e lateralidade de todos os arquivos: " + strings.Join(unclassified, ", ")}
	}
	input.files = files

	// The optional Claude Vision engine attaches the patient identity locally:
	// typed by the operator, or else read by the local OCR from the original
	// EyeSuite (the documents it sees are anonymized).
	switch input.engine = request.FormValue("engine"); input.engine {
	case "", "ocr":
		input.engine = "ocr"
		if request.URL.Query().Get("phase") != "" { // audited as a short pre-step, not an extraction
			return input, &intakeError{status: http.StatusBadRequest, message: "fases identity/anonymize exigem o motor claude"}
		}
	case "claude":
		if input.claudeStatus = claudeVisionStatus(handler.Claude); !input.claudeStatus.Available {
			return input, &intakeError{status: http.StatusServiceUnavailable, message: "Claude Vision indisponível: " + input.claudeStatus.Reason}
		}
		input.phase = request.URL.Query().Get("phase")
		input.localIdentity = LocalIdentity{
			FullName:  strings.TrimSpace(request.FormValue("patientName")),
			BirthDate: strings.TrimSpace(request.FormValue("patientBirthDate")),
		}
		typed := input.localIdentity.FullName != "" || input.localIdentity.BirthDate != ""
		if _, err := time.Parse("2006-01-02", input.localIdentity.BirthDate); typed && (err != nil || input.localIdentity.FullName == "") {
			return input, &intakeError{status: http.StatusUnprocessableEntity, message: "Claude Vision: informe nome e data de nascimento (AAAA-MM-DD) juntos, ou deixe ambos vazios para leitura local do EyeSuite"}
		}
	default:
		return input, &intakeError{status: http.StatusBadRequest, message: "motor de extração desconhecido"}
	}

	if !hasCompleteOpticalBiometry(files) {
		return input, &intakeError{status: http.StatusUnprocessableEntity, message: "biometria óptica (EyeSuite) obrigatória: envie AO ou os arquivos OD e OS"}
	}
	return input, nil
}

// claudeIdentityPhase pre-fills the operator's identity form from the local
// OCR of the original EyeSuite only.
func claudeIdentityPhase(requestContext context.Context, files []UploadedFile) (map[string]any, *intakeError) {
	identity, _, _, errorValue := claudePatientIdentity(requestContext, files, LocalIdentity{})
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	patient, _ := identity["patient"].(map[string]any)
	return map[string]any{"fullName": patient["full_name"], "birthDate": patient["birth_date"]}, nil
}

// claudeIdentityFingerprint resolves the identity like the extraction does.
func claudeIdentityFingerprint(requestContext context.Context, files []UploadedFile, typed LocalIdentity) (string, string, string, *intakeError) {
	identity, _, _, errorValue := claudePatientIdentity(requestContext, files, typed)
	if errorValue != nil {
		return "", "", "", &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	patient, _ := identity["patient"].(map[string]any)
	name, birthDate := fmt.Sprint(patient["full_name"]), fmt.Sprint(patient["birth_date"])
	return name, birthDate, anonymizationIdentitySHA(name, birthDate), nil
}

// claudeAnonymizePhase anonymizes the uploads locally and stores them for the
// operator's review; the token then authorizes the Claude extraction.
// The patient identity (typed, else read locally from the EyeSuite) is what
// the redaction is verified against; without it nothing is anonymized.
func claudeAnonymizePhase(requestContext context.Context, client *fileStorage.Repository, files []UploadedFile, typed LocalIdentity) (map[string]any, *intakeError) {
	name, birthDate, identitySHA, failure := claudeIdentityFingerprint(requestContext, files, typed)
	if failure != nil {
		return nil, failure
	}
	targets, errorValue := newAnonymizerTargets(name, birthDate, files)
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	token := caselayout.NewAnonymizationToken()
	anonymous, errorValue := anonymizeClaudeFiles(requestContext, client, files, token, targets)
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	if saveAnonymizationManifest(requestContext, client, token, identitySHA, anonymous) != nil {
		return nil, &intakeError{status: http.StatusBadGateway, message: "não foi possível guardar a conferência de anonimização"}
	}
	preview, errorValue := anonymizationPreview(requestContext, client, token, anonymous)
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusBadGateway, message: "não foi possível gerar a conferência de anonimização"}
	}
	return preview, nil
}

// analyze extracts the uploads, matches the patient and stores the draft the
// operator confirms; it returns the preview.
func (handler Handler) analyze(requestContext context.Context, request *http.Request, input analyzeRequest, phases *profiling.Phases) (map[string]any, *intakeError) {
	client := handler.Storage
	progress.Report(requestContext, 8, "ocr", "Iniciando extração local")
	phases.Next("extract")
	analysis, failure := handler.extract(requestContext, request, input)
	if failure != nil {
		return nil, failure
	}

	phases.Next("post_extract")
	// The preview shows which exam/eye each file fed.
	exams.ClassifySourceFiles(analysis)
	progressTracking.From(requestContext).CountFields(analysis)
	// Incremental extraction may have fixed patient.birth_date from the first
	// document only: derive it again from every reading.
	patientfeature.NormalizeIdentityFields(analysis)
	if warnings := patientfeature.IdentityWarnings(analysis); len(warnings) > 0 {
		list := make([]any, 0, len(warnings))
		for _, warning := range warnings {
			list = append(list, map[string]any(warning))
		}
		analysis["identity_warnings"] = list
	}

	progress.Report(requestContext, 90, "identity", "Verificando identidade do paciente")
	intakeID := caselayout.NewIntakeID(time.Now())
	progressTracking.From(requestContext).SetIntakeID(intakeID)
	phases.Next("find_case")
	patientMatch, changePreview, failure := handler.matchPatient(requestContext, analysis)
	if failure != nil {
		return nil, failure
	}

	phases.Next("store_drafts")
	progress.Report(requestContext, 93, "storage", "Preparando rascunho")
	storedFiles, failure := storeDraft(requestContext, client, intakeID, input.files, analysis)
	if failure != nil {
		return nil, failure
	}

	progress.Report(requestContext, 99, "preview", "Gerando pré-visualização")
	phases.Next("presign")
	previewFiles := intakeMetadata(input.files)
	for index := range previewFiles {
		signedURL, errorValue := client.PresignGet(requestContext, storedFiles[index].Key)
		if errorValue != nil {
			// The preview still works; the link is re-signed on reconnect.
			log.Printf("intake: presign of draft %s file %d failed: %v", intakeID, index, errorValue)
		}
		previewFiles[index].SignedURL = signedURL
		previewFiles[index].Key = storedFiles[index].Key
	}
	progress.Report(requestContext, 100, "complete", "Análise concluída")
	return map[string]any{
		"intakeId":      intakeID,
		"files":         previewFiles,
		"analysis":      analysis,
		"patientMatch":  patientMatch,
		"changePreview": changePreview,
		"message":       "Documentos e análise armazenados. Confira a extração antes de confirmar.",
	}, nil
}

// extract runs the request's engine: local OCR (reusing checkpoints) or Claude
// Vision over the anonymized copies the operator reviewed.
func (handler Handler) extract(requestContext context.Context, request *http.Request, input analyzeRequest) (map[string]any, *intakeError) {
	if input.engine != "claude" {
		analysis, errorValue := extractPatient(progress.WithRange(requestContext, 8, 88), input.files, handler.OpenAI,
			&checkpointer{storage: handler.Storage, force: input.force, reusable: input.reusable})
		if errorValue != nil {
			return nil, &intakeError{status: http.StatusBadGateway, message: errorValue.Error()}
		}
		return analysis, nil
	}
	token := request.FormValue("anonymizationToken")
	if token == "" {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: "confirme a anonimização antes de iniciar o Claude Vision"}
	}
	progress.Report(requestContext, 9, "identity", "Lendo identificação do paciente localmente")
	identity, identitySource, eyesuiteRead, errorValue := claudePatientIdentity(requestContext, input.files, input.localIdentity)
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	// The reviewed copies are used only for the same originals, identity and
	// anonymizer version they were reviewed with.
	patient, _ := identity["patient"].(map[string]any)
	claudeFiles, approval, errorValue := loadAnonymizedClaudeFiles(requestContext, handler.Storage, token,
		anonymizationIdentitySHA(fmt.Sprint(patient["full_name"]), fmt.Sprint(patient["birth_date"])), input.files, time.Now())
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusUnprocessableEntity, message: errorValue.Error()}
	}
	progress.Report(requestContext, 10, "anonymization", "Anonimização conferida")
	localDates := claudeLocalMeasurementDates(requestContext, input.files)
	analysis, errorValue := extractPatientClaude(progress.WithRange(requestContext, 12, 88), handler.Claude, input.claudeStatus, claudeFiles, identity, identitySource, localDates)
	if errorValue != nil {
		return nil, &intakeError{status: http.StatusBadGateway, message: errorValue.Error()}
	}
	// Kept with the case: what the operator confirmed and was sent, and when.
	// The operator's identity is not authenticated (no per-person login).
	if notes, ok := analysis["extraction_notes"].(map[string]any); ok {
		sent := make([]any, len(approval.Manifest.Files))
		for index, entry := range approval.Manifest.Files {
			sent[index] = map[string]any{"original_sha256": entry.OriginalSHA, "anonymized_sha256": entry.AnonymizedSHA}
		}
		notes["anonymization_approval"] = map[string]any{
			"operator_confirmed": approval.OperatorConfirmed, "operator_identity_authenticated": false, "approved_at": approval.ApprovedAt, "anonymizer_version": approval.Manifest.Version,
			"identity_sha256": approval.Manifest.IdentitySHA, "files": sent,
		}
	}
	progress.Report(requestContext, 89, "identity", "Lendo datas dos exames localmente")
	claudeLocalExamDates(requestContext, input.files, analysis, eyesuiteRead)
	return analysis, nil
}

// matchPatient finds the existing case of the analysis's patient and, when
// there is none, flags patients with the same birth date and another name
// (an OCR error or a namesake: flagged for review, never merged or guessed).
func (handler Handler) matchPatient(requestContext context.Context, analysis map[string]any) (map[string]any, any, *intakeError) {
	patientMatch := map[string]any{"status": "unresolved"}
	key, identifiable := patientfeature.Identity(analysis)
	if !identifiable {
		return patientMatch, nil, nil
	}
	patientMatch["status"] = "new"
	caseID, existingAnalysis, found, errorValue := cases.FindExistingPatientCase(requestContext, handler.Storage, analysis)
	if errorValue != nil {
		return nil, nil, &intakeError{status: http.StatusBadGateway, message: "não foi possível verificar pacientes existentes"}
	}
	if found {
		patientMatch["status"], patientMatch["caseId"] = "existing", caseID
		if patient, ok := existingAnalysis["patient"].(map[string]any); ok {
			if name, ok := patient["full_name"].(string); ok {
				patientMatch["patientName"] = name
			}
		}
		return patientMatch, patientfeature.BuildChangePreview(existingAnalysis, analysis), nil
	}

	birth, _ := patientfeature.CanonicalBirthDate(analysis)
	candidates, errorValue := patientfeature.Candidates(handler.Database, key, birth, "")
	if errorValue != nil {
		return nil, nil, &intakeError{status: http.StatusInternalServerError, message: "não foi possível verificar pacientes existentes"}
	}
	// Preview existence comes from case storage (above), so every same-birth
	// patient is a warning here, whatever the SQL exact/similar split says.
	for _, other := range candidates.SameBirth {
		warnings, _ := analysis["identity_warnings"].([]any)
		analysis["identity_warnings"] = append(warnings, map[string]any{
			"code":   "nome_divergente_paciente_existente",
			"caseId": other.CaseID,
			"name":   other.FullName,
			"detail": "já existe paciente com a mesma data de nascimento e nome diferente; revisar antes de confirmar",
		})
	}
	return patientMatch, nil, nil
}

// storeDraft stores the uploads under their canonical names and the draft
// (files + analysis) under intakeID; on failure nothing it wrote is left.
func storeDraft(requestContext context.Context, client *fileStorage.Repository, intakeID string, files []UploadedFile, analysis map[string]any) ([]FileMetadata, *intakeError) {
	patientName := ""
	if patient, ok := analysis["patient"].(map[string]any); ok {
		patientName, _ = patient["full_name"].(string)
	}
	storedFiles := make([]FileMetadata, 0, len(files))
	keys := make([]string, 0, len(files)+1)
	failed := func(status int, message string) ([]FileMetadata, *intakeError) {
		client.Cleanup(requestContext, keys)
		return nil, &intakeError{status: status, message: message}
	}
	for index, uploaded := range files {
		progress.Report(requestContext, 94+index*4/len(files), "storage", fmt.Sprintf("Armazenando documento %d/%d", index+1, len(files)))
		metadata := uploaded.Metadata
		extension := strings.TrimPrefix(filepath.Ext(metadata.Filename), ".")
		if extension == "" {
			extension = "bin"
		}
		metadata.CanonicalFilename = classification.CanonicalExamFilename(patientName, metadata.ExamType, metadata.Eye, extension, metadata.SHA256)
		metadata.Key = caselayout.DraftObjectKey(intakeID, metadata.CanonicalFilename)
		if client.Put(requestContext, metadata.Key, uploaded.Data, metadata.ContentType) != nil {
			return failed(http.StatusBadGateway, "não foi possível armazenar o rascunho")
		}
		keys = append(keys, metadata.Key)
		storedFiles = append(storedFiles, metadata)
	}
	draft, errorValue := json.Marshal(storedIntake{CreatedAt: time.Now().UTC(), Files: storedFiles, Analysis: analysis})
	if errorValue != nil {
		return failed(http.StatusInternalServerError, "não foi possível montar o rascunho")
	}
	if client.Put(requestContext, caselayout.DraftKey(intakeID), draft, "application/json") != nil {
		return failed(http.StatusBadGateway, "não foi possível armazenar o rascunho")
	}
	return storedFiles, nil
}

func hasCompleteOpticalBiometry(files []UploadedFile) bool {
	hasAO, hasOD, hasOS := false, false, false
	for _, file := range files {
		if file.Metadata.ExamType != examtype.IOLCalculation {
			continue
		}
		switch file.Metadata.Eye {
		case "AO":
			hasAO = true
		case "OD":
			hasOD = true
		case "OS":
			hasOS = true
		}
	}
	return hasAO || (hasOD && hasOS)
}

// ApproveAnonymization records the operator's explicit confirmation of a
// reviewed anonymization (POST {"token", "confirmed": true}). It records no
// identity: RefratIA has no per-person login. The extraction then accepts
// only the approved copies (loadAnonymizedClaudeFiles).
func (handler Handler) ApproveAnonymization(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token     string `json:"token"`
		Confirmed bool   `json:"confirmed"`
	}
	if json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&body) != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	approval, errorValue := approveAnonymization(request.Context(), handler.Storage, body.Token, body.Confirmed, time.Now())
	if errorValue != nil {
		httpresponse.WriteError(responseWriter, http.StatusUnprocessableEntity, errorValue.Error())
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"operatorConfirmed": approval.OperatorConfirmed, "approvedAt": approval.ApprovedAt})
}

func anonymizationPreview(ctx context.Context, client *fileStorage.Repository, token string, files []UploadedFile) (map[string]any, error) {
	previewFiles := make([]FileMetadata, len(files))
	for index, file := range files {
		metadata := file.Metadata
		signedURL, signErr := client.PresignGet(ctx, file.Metadata.Key)
		if signErr != nil {
			return nil, signErr
		}
		metadata.SignedURL = signedURL
		previewFiles[index] = metadata
	}
	return map[string]any{
		"token": token,
		"files": previewFiles,
	}, nil
}

func (handler Handler) ConfirmIntake(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	phases := profiling.StartPhases(request.Context(), "confirm")
	defer phases.End()
	phases.Next("read_body")
	request.Body = http.MaxBytesReader(responseWriter, request.Body, 1<<20)
	var confirmRequest struct {
		IntakeID         string            `json:"intakeId"`
		IdentityDecision *identityDecision `json:"identityDecision"`
	}
	if json.NewDecoder(request.Body).Decode(&confirmRequest) != nil || !caselayout.ValidIntakeID(confirmRequest.IntakeID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "rascunho inválido")
		return
	}
	progressTracking.From(request.Context()).SetIntakeID(confirmRequest.IntakeID)

	client := handler.Storage

	phases.Next("load_receipt_and_draft")
	// A retried confirmation returns the case it already resolved, also when
	// the intake was merged into an existing patient.
	receipt, confirmed, receiptErr := cases.LoadConfirmationReceipt(request.Context(), client, confirmRequest.IntakeID)
	if receiptErr != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível consultar a confirmação")
		return
	}
	if confirmed {
		writeConfirmation(request.Context(), responseWriter, receipt.CaseID, receipt.AnalysisKey, receipt.Action)
		return
	}

	defaultCaseID := caselayout.CaseIDForIntake(confirmRequest.IntakeID)
	defaultAnalysisKey := caselayout.MarkerKey(defaultCaseID)
	draftKey := caselayout.DraftKey(confirmRequest.IntakeID)

	draft, loadErr := loadDraft(request.Context(), client, confirmRequest.IntakeID)
	if fileStorage.IsNotFound(loadErr) {
		// Confirmations made before receipts existed.
		if _, headErr := client.Head(request.Context(), defaultAnalysisKey); headErr == nil {
			writeConfirmation(request.Context(), responseWriter, defaultCaseID, defaultAnalysisKey, "created")
			return
		}
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "rascunho não encontrado")
		return
	}
	if loadErr != nil && !fileStorage.IsCorrupt(loadErr) {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler o rascunho")
		return
	}
	if loadErr != nil ||
		time.Since(draft.CreatedAt) > caselayout.DraftTTL ||
		validateStoredAnalysis(draft.Analysis, draft.Files) != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "rascunho inválido ou expirado")
		return
	}
	// The identity is checked by commitIntake before any write (C2).
	for _, file := range draft.Files {
		if file.ExamType == "" || file.Eye == "" {
			httpresponse.WriteError(responseWriter, http.StatusUnprocessableEntity, "arquivo sem exame e lateralidade classificados")
			return
		}
	}

	phases.Next("commit")
	receipt, commitErr := handler.commitIntake(request.Context(), draft, defaultCaseID, confirmRequest.IdentityDecision)
	if commitErr != nil {
		var httpErr *intakeError
		switch {
		case errors.As(commitErr, &httpErr) && httpErr.body != nil:
			httpresponse.WriteJSON(responseWriter, httpErr.status, httpErr.body)
		case errors.As(commitErr, &httpErr):
			httpresponse.WriteError(responseWriter, httpErr.status, httpErr.message)
		case errors.Is(commitErr, patientfeature.ErrIdentity):
			httpresponse.WriteError(responseWriter, http.StatusUnprocessableEntity, "não foi possível salvar o paciente: nome ou data de nascimento estão incompletos ou conflitantes")
		default:
			log.Printf("confirm %s: %v", confirmRequest.IntakeID, commitErr)
			httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível salvar o paciente")
		}
		return
	}
	caseID, analysisKey, action := receipt.CaseID, receipt.AnalysisKey, receipt.Action

	phases.Next("store_receipt")
	// The receipt is stored before the draft is consumed: if it fails, the
	// case may already be updated but the draft stays for an idempotent retry.
	if receiptErr := cases.StoreConfirmationReceipt(request.Context(), client, confirmRequest.IntakeID, receipt); receiptErr != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível finalizar a confirmação")
		return
	}

	phases.Next("cleanup_drafts")
	draftKeys := make([]string, 0, len(draft.Files)+1)
	for _, file := range draft.Files {
		draftKeys = append(draftKeys, file.Key)
	}
	client.Cleanup(request.Context(), append(draftKeys, draftKey))

	phases.Next("write_response")
	writeConfirmation(request.Context(), responseWriter, caseID, analysisKey, action)
}

func (failure *intakeError) Error() string { return failure.message }

// commitIntake resolves the identity of the draft (asking for a decision when
// it only resembles an existing patient) and commits it with cases.Confirm.
func (handler Handler) commitIntake(executionContext context.Context, draft storedIntake, defaultCaseID string, decision *identityDecision) (cases.ConfirmationReceipt, error) {
	identityKey, fullName, birthDate, errorValue := patientfeature.IdentityFromAnalysis(draft.Analysis)
	if errorValue != nil {
		return cases.ConfirmationReceipt{}, errorValue
	}
	patientfeature.NormalizeIdentityFields(draft.Analysis)

	// C2: same birth date + similar-but-different name and no exact match is a
	// possible OCR typo: ask for a decision, write nothing (no Garage, no SQL).
	precheck := profiling.Start(executionContext, "confirm.commit.precheck")
	lookup, errorValue := patientfeature.Candidates(handler.Database, identityKey, birthDate, fullName)
	if errorValue != nil {
		return cases.ConfirmationReceipt{}, errorValue
	}
	if !lookup.Exact {
		candidates := lookup.SimilarName
		if len(candidates) > 0 {
			switch {
			case decision != nil && decision.Action == "new":
			case decision != nil && decision.Action == "existing":
				var chosen *patientfeature.Patient
				for index := range candidates {
					if candidates[index].CaseID == decision.CaseID {
						chosen = &candidates[index]
					}
				}
				if chosen == nil {
					return cases.ConfirmationReceipt{}, &intakeError{status: http.StatusBadRequest, message: "caseId da decisão não é um candidato"}
				}
				// Keeps the existing identity_key/name; records the new reading.
				warnings, _ := draft.Analysis["identity_warnings"].([]any)
				draft.Analysis["identity_warnings"] = append(warnings, map[string]any{
					"code":   "nome_variante",
					"name":   fullName,
					"detail": "leitura de nome diferente mesclada ao paciente existente por decisão do revisor",
				})
				identityKey, fullName = chosen.IdentityKey, chosen.FullName
			default:
				list := make([]map[string]any, 0, len(candidates))
				for _, candidate := range candidates {
					list = append(list, map[string]any{"caseId": candidate.CaseID, "name": candidate.FullName})
				}
				return cases.ConfirmationReceipt{}, &intakeError{
					status:  http.StatusConflict,
					message: "identity_review_required",
					body:    map[string]any{"error": "identity_review_required", "candidates": list},
				}
			}
		}
	}

	precheck.End(nil)
	files := make([]cases.DraftFile, len(draft.Files))
	for index, file := range draft.Files {
		files[index] = cases.DraftFile{Key: file.Key, Filename: file.Filename, SHA256: file.SHA256, ContentType: file.ContentType, Size: file.Size, ExamType: file.ExamType, Eye: file.Eye}
	}
	receipt, errorValue := cases.Confirm(executionContext, handler.Database, handler.Storage, cases.Draft{
		IdentityKey: identityKey, FullName: fullName, BirthDate: birthDate,
		DefaultCaseID: defaultCaseID, Analysis: draft.Analysis, Files: files,
	})
	var confirmError *cases.ConfirmError
	if errors.As(errorValue, &confirmError) {
		return receipt, &intakeError{status: confirmError.Status, message: confirmError.Message}
	}
	return receipt, errorValue
}

func (handler Handler) DeleteIntake(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodDelete {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	intakeID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/intakes/"), "/")
	if !caselayout.ValidIntakeID(intakeID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "rascunho inválido")
		return
	}
	client := handler.Storage
	draft, errorValue := loadDraft(request.Context(), client, intakeID)
	if fileStorage.IsNotFound(errorValue) {
		responseWriter.WriteHeader(http.StatusNoContent)
		return
	}
	if errorValue != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler o rascunho")
		return
	}
	keys := []string{caselayout.DraftKey(intakeID)}
	prefix := caselayout.DraftPrefix(intakeID)
	for _, file := range draft.Files {
		if strings.HasPrefix(file.Key, prefix) {
			keys = append(keys, file.Key)
		}
	}
	client.Cleanup(request.Context(), keys)
	responseWriter.WriteHeader(http.StatusNoContent)
}

// loadDraft reads the stored draft of intakeID (fileStorage errors as they are).
func loadDraft(ctx context.Context, store *fileStorage.Repository, intakeID string) (storedIntake, error) {
	var draft storedIntake
	err := store.ReadJSON(ctx, caselayout.DraftKey(intakeID), caselayout.MaxAnalysisSize+(1<<20), &draft)
	return draft, err
}

func writeConfirmation(executionContext context.Context, responseWriter http.ResponseWriter, caseID, analysisKey, action string) {
	progressTracking.From(executionContext).SetCase(caseID, action)
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"caseId":      caseID,
		"analysisKey": analysisKey,
		"action":      action,
	})
}

// draftCleanupInterval spaces the expired-draft sweeps: listing every draft
// on each analyze cost one bucket listing per request.
const draftCleanupInterval = time.Hour

var lastDraftCleanup atomic.Int64

// cleanupExpiredDrafts deletes drafts older than caselayout.DraftTTL, at most
// once per draftCleanupInterval per process.
func cleanupExpiredDrafts(executionContext context.Context, client *fileStorage.Repository) {
	last, now := lastDraftCleanup.Load(), time.Now().UnixNano()
	if now-last < int64(draftCleanupInterval) || !lastDraftCleanup.CompareAndSwap(last, now) {
		return
	}
	keys := make([]string, 0)
	for object, errorValue := range client.ListAll(executionContext, caselayout.DraftsPrefix) {
		if errorValue != nil {
			log.Printf("intake: expired-draft cleanup skipped: %v", errorValue)
			return
		}
		if object.LastModified != nil && time.Since(*object.LastModified) > caselayout.DraftTTL {
			keys = append(keys, aws.ToString(object.Key))
		}
	}
	client.Cleanup(executionContext, keys)
}
