// Package dropzone holds the raw exam files of one patient saved before the
// analysis, until the case is confirmed. The files are stored untouched under their own prefix, next to a
// batch.json that lists them: no OCR, no analysis, no case or exam rows.
package dropzone

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/upload"
)

const (
	// Prefix holds one folder per batch: its files and its batch.json.
	Prefix    = "refratia/dropzone/"
	BatchFile = "batch.json"

	batchIDPrefix  = "dropzone-"
	stampLayout    = "20060102T150405Z"
	maxBatchSize   = 1 << 20
	maxPatientName = 200
)

// Batch is the batch.json of one drop: the source of the inbox listing.
type Batch struct {
	BatchID     string           `json:"batchId"`
	Source      string           `json:"source"`
	PatientName string           `json:"patientName"`
	UploadedAt  string           `json:"uploadedAt"`
	Files       []BatchFileEntry `json:"files"`
}

type BatchFileEntry struct {
	Filename    string `json:"filename"`
	Path        string `json:"path"`
	ExamType    string `json:"examType"`
	Eye         string `json:"eye"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	// SignedURL is set only in listing responses, never persisted.
	SignedURL string `json:"signedUrl,omitempty"`
}

type Handler struct {
	Storage    *fileStorage.Repository
	WriteToken string
}

func NewBatchID(now time.Time) string {
	return batchIDPrefix + now.UTC().Format(stampLayout) + "-" + caselayout.RandomToken()
}

// ValidBatchID applies the same shape check as the case and intake IDs.
func ValidBatchID(id string) bool {
	rest, ok := strings.CutPrefix(id, batchIDPrefix)
	stamp, token, found := strings.Cut(rest, "-")
	if !ok || !found || len(token) != 8 {
		return false
	}
	_, timeError := time.Parse(stampLayout, stamp)
	_, tokenError := hex.DecodeString(token)
	return timeError == nil && tokenError == nil
}

func BatchPrefix(id string) string { return Prefix + id + "/" }

// IsBatchObject reports whether key is a file of the batch: inside its folder,
// not the folder itself, not batch.json, and without path escapes.
func IsBatchObject(id, key string) bool {
	prefix := BatchPrefix(id)
	return strings.HasPrefix(key, prefix) && key != prefix && key != prefix+BatchFile && !strings.Contains(key, "..")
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
		BatchID     string `json:"batchId"`
		Filename    string `json:"filename"`
		ContentType string `json:"contentType"`
		Size        int64  `json:"size"`
	}
	if decodeError := json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&payload); decodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	batchID := payload.BatchID
	if batchID == "" {
		batchID = NewBatchID(time.Now())
	} else if !ValidBatchID(batchID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "lote inválido")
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
	key := BatchPrefix(batchID) + caselayout.RandomToken() + "-" + strings.ReplaceAll(payload.Filename, " ", "-")
	uploadURL, presignError := handler.Storage.PresignPut(request.Context(), key, payload.ContentType)
	if presignError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível gerar a URL de upload")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"batchId":   batchID,
		"uploadUrl": uploadURL,
		"path":      key,
		"headers":   map[string]string{"Content-Type": payload.ContentType},
	})
}

// ServeConfirm checks that every file of the batch is in storage and writes
// batch.json, the batch's only record.
func (handler Handler) ServeConfirm(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}
	var payload struct {
		BatchID     string           `json:"batchId"`
		PatientName string           `json:"patientName"`
		Files       []BatchFileEntry `json:"files"`
	}
	if decodeError := json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&payload); decodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	patientName := strings.TrimSpace(payload.PatientName)
	if !ValidBatchID(payload.BatchID) || patientName == "" || utf8.RuneCountInString(patientName) > maxPatientName || len(payload.Files) == 0 {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "lote inválido")
		return
	}
	// Checked before any storage call: two entries with one path or one filename would share an object or hide a file.
	seenPaths, seenNames := map[string]bool{}, map[string]bool{}
	for _, file := range payload.Files {
		if seenPaths[file.Path] || seenNames[file.Filename] {
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivos duplicados no lote")
			return
		}
		seenPaths[file.Path], seenNames[file.Filename] = true, true
	}
	ctx := request.Context()
	files := payload.Files
	for index := range files {
		file := &files[index]
		if !IsBatchObject(payload.BatchID, file.Path) {
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivo inválido")
			return
		}
		head, headError := handler.Storage.Head(ctx, file.Path)
		if fileStorage.IsNotFound(headError) {
			httpresponse.WriteError(responseWriter, http.StatusNotFound, "arquivo não encontrado no Garage")
			return
		}
		if headError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível consultar o arquivo")
			return
		}
		file.Size = aws.ToInt64(head.ContentLength)
		file.SignedURL = ""
	}

	batch := Batch{
		BatchID:     payload.BatchID,
		Source:      "dropzone",
		PatientName: patientName,
		UploadedAt:  time.Now().UTC().Format(time.RFC3339),
		Files:       files,
	}
	encoded, encodeError := json.MarshalIndent(batch, "", "  ")
	if encodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível montar o lote")
		return
	}
	if putError := handler.Storage.Put(ctx, BatchPrefix(batch.BatchID)+BatchFile, encoded, "application/json"); putError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível salvar o lote")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, batch)
}

// deleteBatch removes one batch: its record first, so a partial failure never
// leaves a listed batch without files.
func (handler Handler) deleteBatch(responseWriter http.ResponseWriter, request *http.Request) {
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}
	batchID := request.URL.Query().Get("batchId")
	if !ValidBatchID(batchID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "lote inválido")
		return
	}
	ctx := request.Context()
	keys := []string{}
	for object, listError := range handler.Storage.ListAll(ctx, BatchPrefix(batchID)) {
		if listError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível listar o lote")
			return
		}
		if key := aws.ToString(object.Key); IsBatchObject(batchID, key) {
			keys = append(keys, key)
		}
	}
	if deleteError := handler.Storage.Delete(ctx, BatchPrefix(batchID)+BatchFile); deleteError != nil && !fileStorage.IsNotFound(deleteError) {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível excluir o lote")
		return
	}
	handler.Storage.Cleanup(ctx, keys)
	responseWriter.WriteHeader(http.StatusNoContent)
}

// ServeDownload returns one file of a batch, so the page can reopen it for
// analysis without depending on the storage's CORS rules.
func (handler Handler) ServeDownload(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	batchID, path := request.URL.Query().Get("batchId"), request.URL.Query().Get("path")
	if !ValidBatchID(batchID) || !IsBatchObject(batchID, path) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivo inválido")
		return
	}
	data, readError := handler.Storage.ReadBytes(request.Context(), path, upload.MaxFileSize)
	if fileStorage.IsNotFound(readError) {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "arquivo não encontrado")
		return
	}
	if readError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler o arquivo")
		return
	}
	responseWriter.Header().Set("Content-Type", "application/octet-stream")
	responseWriter.Header().Set("Content-Disposition", "attachment")
	_, _ = responseWriter.Write(data)
}

// ServeList answers GET (every batch, newest first) and DELETE ?batchId=.
func (handler Handler) ServeList(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodDelete {
		handler.deleteBatch(responseWriter, request)
		return
	}
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx := request.Context()
	batches := []Batch{}
	// ListFolders yields full prefixes ("refratia/dropzone/<id>/").
	for folder, listError := range handler.Storage.ListFolders(ctx, Prefix) {
		if listError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível listar a caixa de entrada")
			return
		}
		batchID := strings.TrimSuffix(strings.TrimPrefix(folder, Prefix), "/")
		var batch Batch
		readError := handler.Storage.ReadJSON(ctx, BatchPrefix(batchID)+BatchFile, maxBatchSize, &batch)
		if fileStorage.IsNotFound(readError) || fileStorage.IsCorrupt(readError) {
			// Only the batch id is logged (no PII).
			log.Printf("dropzone: skipping batch %s: %v", batchID, readError)
			continue
		}
		if readError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler a caixa de entrada")
			return
		}
		for index := range batch.Files {
			signedURL, signError := handler.Storage.PresignGet(ctx, batch.Files[index].Path)
			if signError != nil {
				httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível assinar os arquivos")
				return
			}
			batch.Files[index].SignedURL = signedURL
		}
		batches = append(batches, batch)
	}
	sort.Slice(batches, func(left, right int) bool { return batches[left].UploadedAt > batches[right].UploadedAt })
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"batches": batches})
}
