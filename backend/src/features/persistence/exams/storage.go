package exams

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/upload"
)

// listExams lists the saved documents from the exams table, one entry per
// document (the OD and OS rows of an AO document are one entry). Objects in a
// case folder without a row (superseded or uncommitted copies) are garbage
// that cmd/reconcile reports.
func (handler Handler) listExams(responseWriter http.ResponseWriter, request *http.Request) {
	var rows []Exam
	if err := handler.Database.WithContext(request.Context()).Where("bucket = ?", handler.Storage.Bucket).Order("id").Find(&rows).Error; err != nil {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível listar os exames")
		return
	}
	patientIDs := []uint{}
	for _, row := range rows {
		if row.PatientID != nil {
			patientIDs = append(patientIDs, *row.PatientID)
		}
	}
	names := map[uint]string{}
	if len(patientIDs) > 0 {
		var patients []patientfeature.Patient
		if err := handler.Database.WithContext(request.Context()).Where("id IN ?", patientIDs).Find(&patients).Error; err != nil {
			httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível listar os exames")
			return
		}
		for _, patient := range patients {
			names[patient.ID] = patient.FullName
		}
	}

	type storedExam struct {
		CaseID       string `json:"caseId"`
		PatientName  string `json:"patientName"`
		Filename     string `json:"filename"`
		Exam         string `json:"exam,omitempty"`
		Eye          string `json:"eye,omitempty"`
		ContentType  string `json:"contentType,omitempty"`
		Path         string `json:"path"`
		SignedURL    string `json:"signedUrl,omitempty"`
		Size         int64  `json:"size"`
		LastModified string `json:"lastModified,omitempty"`
		Referenced   bool   `json:"referenced"`
	}
	exams := make([]storedExam, 0, len(rows))
	byObject := map[string]int{}
	signFailed := 0
	var signError error
	for _, row := range rows {
		if index, seen := byObject[row.ObjectKey]; seen {
			// Only an AO document has more than one row (OD and OS).
			exams[index].Eye = "AO"
			continue
		}
		byObject[row.ObjectKey] = len(exams)
		examKey := row.ExamType
		if examKey == Unclassified {
			examKey = "" // hand-uploaded documents: the page shows "Não processado"
		}
		patientName := row.PatientName
		if row.PatientID != nil && names[*row.PatientID] != "" {
			patientName = names[*row.PatientID]
		}
		if strings.TrimSpace(patientName) == "" {
			patientName = "Paciente não identificado"
		}
		signedURL, err := handler.Storage.PresignGet(request.Context(), row.ObjectKey)
		if err != nil {
			signFailed, signError = signFailed+1, err
		}
		exams = append(exams, storedExam{
			CaseID:       row.CaseID,
			PatientName:  patientName,
			Filename:     filepath.Base(row.ObjectKey),
			Exam:         examKey,
			Eye:          row.Eye,
			ContentType:  row.ContentType,
			Path:         row.ObjectKey,
			SignedURL:    signedURL,
			Size:         row.Size,
			LastModified: row.CreatedAt.UTC().Format(time.RFC3339), // first confirm = upload time
			Referenced:   row.Referenced,
		})
	}
	if signFailed > 0 {
		// Counts only: keys name patients.
		log.Printf("exams: %d of %d signed URLs failed (last error type %T)", signFailed, len(exams), signError)
	}
	sort.SliceStable(exams, func(left, right int) bool {
		if exams[left].LastModified != exams[right].LastModified {
			return exams[left].LastModified > exams[right].LastModified
		}
		return exams[left].Filename < exams[right].Filename
	})
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"exams": exams})
}

func (handler Handler) ServeDownload(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	caseID := request.URL.Query().Get("caseId")
	path := request.URL.Query().Get("path")
	if !caselayout.ValidCaseID(caseID) || !caselayout.IsCaseObject(caseID, path) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivo inválido")
		return
	}
	object, downloadError := handler.Storage.Get(request.Context(), path)
	if downloadError != nil {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "arquivo não encontrado")
		return
	}
	defer object.Body.Close()

	contentType := aws.ToString(object.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	filename := strings.NewReplacer("\"", "", "\r", "", "\n", "").Replace(filepath.Base(path))
	responseWriter.Header().Set("Content-Type", contentType)
	responseWriter.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	if object.ContentLength != nil {
		responseWriter.Header().Set("Content-Length", fmt.Sprintf("%d", *object.ContentLength))
	}
	_, _ = io.Copy(responseWriter, object.Body)
}

func (handler Handler) ServeUploadURL(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}
	var payload struct {
		CaseID      string `json:"caseId"`
		Filename    string `json:"filename"`
		ContentType string `json:"contentType"`
		Size        int64  `json:"size"`
	}
	if decodeError := json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&payload); decodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	if !caselayout.ValidCaseID(payload.CaseID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "caso inválido")
		return
	}
	payload.Filename = filepath.Base(strings.TrimSpace(payload.Filename))
	if payload.Filename == "" || payload.Filename == "." {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "nome de arquivo inválido")
		return
	}
	if payload.Size <= 0 || payload.Size > upload.MaxFileSize {
		httpresponse.WriteError(responseWriter, http.StatusRequestEntityTooLarge, fmt.Sprintf("arquivo deve ter no máximo %d MB", upload.MaxFileSize>>20))
		return
	}
	if !upload.AllowedTypes[payload.ContentType] {
		httpresponse.WriteError(responseWriter, http.StatusUnsupportedMediaType, "tipo de arquivo não suportado")
		return
	}
	if _, markerError := handler.Storage.Head(request.Context(), caselayout.MarkerKey(payload.CaseID)); markerError != nil {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "caso não encontrado")
		return
	}
	key := caselayout.CaseObjectKey(payload.CaseID, fmt.Sprintf("%d-%s", time.Now().UTC().UnixNano(), safeName(payload.Filename)))
	uploadURL, presignError := handler.Storage.PresignPut(request.Context(), key, payload.ContentType)
	if presignError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível gerar a URL de upload")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"uploadUrl": uploadURL,
		"path":      key,
		"headers":   map[string]string{"Content-Type": payload.ContentType},
	})
}

// removeExam deletes a saved document: first from the case manifest, then the
// object (restoring the manifest if that fails), then its rows. An object
// already gone from storage still has its manifest entry and rows removed.
func (handler Handler) removeExam(responseWriter http.ResponseWriter, request *http.Request) {
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}
	var payload struct {
		CaseID string `json:"caseId"`
		Path   string `json:"path"`
	}
	if decodeError := json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&payload); decodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	if !caselayout.ValidCaseID(payload.CaseID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "caso inválido")
		return
	}
	if !caselayout.IsCaseObject(payload.CaseID, payload.Path) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivo inválido")
		return
	}
	ctx, store := request.Context(), handler.Storage
	_, headError := store.Head(ctx, payload.Path)
	objectGone := fileStorage.IsNotFound(headError)
	if headError != nil && !objectGone {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível consultar o arquivo")
		return
	}

	analysis, original, manifestReadError := caselayout.LoadMarkerBytes(ctx, store, payload.CaseID)
	// A manifest that exists but cannot be read would be left pointing at the
	// deleted object: fail before touching anything.
	if manifestReadError != nil && !fileStorage.IsNotFound(manifestReadError) {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler o manifesto do caso")
		return
	}
	markerKey := caselayout.MarkerKey(payload.CaseID)
	manifestChanged := manifestReadError == nil && patientfeature.RemoveSource(analysis, payload.Path)
	if manifestChanged {
		updated, encodeError := json.MarshalIndent(analysis, "", "  ")
		if encodeError != nil {
			httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível atualizar o manifesto")
			return
		}
		if writeError := store.Put(ctx, markerKey, updated, "application/json"); writeError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível atualizar o manifesto")
			return
		}
	}

	if !objectGone {
		if deleteError := store.Delete(ctx, payload.Path); deleteError != nil {
			if manifestChanged {
				if restoreError := store.Put(ctx, markerKey, original, "application/json"); restoreError != nil {
					log.Printf("exam delete: manifest rollback failed for %s: %v", payload.CaseID, restoreError)
					httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível excluir o arquivo e restaurar o manifesto")
					return
				}
			}
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível excluir o arquivo")
			return
		}
	}

	if deleteError := handler.Database.Where("object_key = ? AND bucket = ?", payload.Path, store.Bucket).Delete(&Exam{}).Error; deleteError != nil {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "arquivo excluído, mas não foi possível excluir seus metadados")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"deleted":         true,
		"path":            payload.Path,
		"manifestUpdated": manifestChanged,
	})
}
