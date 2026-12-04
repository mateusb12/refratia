package cases

import (
	"context"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"gorm.io/gorm"

	"refratia/backend/src/features/persistence/exams"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
)

// Handler serves /api/cases and /api/cases/{caseId}.
type Handler struct {
	Database   *gorm.DB
	Storage    *fileStorage.Repository
	WriteToken string
}

func (handler Handler) ServeCases(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	type storedCase struct {
		CaseID      string `json:"caseId"`
		PatientName string `json:"patientName"`
		AnalysisKey string `json:"analysisKey"`
	}
	cases := []storedCase{}
	for caseID, listError := range caselayout.CaseIDs(request.Context(), handler.Storage) {
		if listError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível listar os casos")
			return
		}
		analysis, loadError := caselayout.LoadMarker(request.Context(), handler.Storage, caseID)
		if fileStorage.IsNotFound(loadError) || fileStorage.IsCorrupt(loadError) {
			// A folder without a usable marker is not listed; only the id is
			// logged (no PII).
			log.Printf("cases: skipping case %s: %v", caseID, loadError)
			continue
		}
		if loadError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler os casos")
			return
		}
		patient, _ := analysis["patient"].(map[string]any)
		fullName, _ := patient["full_name"].(string)
		cases = append(cases, storedCase{CaseID: caseID, PatientName: fullName, AnalysisKey: caselayout.MarkerKey(caseID)})
	}
	sort.Slice(cases, func(left, right int) bool { return cases[left].CaseID > cases[right].CaseID })
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"cases": cases})
}

func (handler Handler) ServeCase(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodDelete {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	caseID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/cases/"), "/")
	if !caselayout.ValidCaseID(caseID) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "caso inválido")
		return
	}
	if request.Method == http.MethodDelete {
		handler.deleteCase(responseWriter, request, caseID)
		return
	}
	analysis, loadError := caselayout.LoadMarker(request.Context(), handler.Storage, caseID)
	if fileStorage.IsNotFound(loadError) {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "caso não encontrado")
		return
	}
	if loadError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler a análise do caso")
		return
	}
	handler.Storage.SignFiles(request.Context(), analysis["source_files"], "path", func(key string) bool {
		return caselayout.IsCaseObject(caseID, key)
	})
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"caseId": caseID, "analysis": analysis})
}

func (handler Handler) deleteCase(responseWriter http.ResponseWriter, request *http.Request, caseID string) {
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}
	ctx, store := request.Context(), handler.Storage
	marker := caselayout.MarkerKey(caseID)
	objectKeys := []string{}
	markerExists := false
	for object, listError := range store.ListAll(ctx, caselayout.CasePrefix(caseID)) {
		if listError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível listar os arquivos do caso")
			return
		}
		if key := aws.ToString(object.Key); key == marker {
			markerExists = true
		} else {
			objectKeys = append(objectKeys, key)
		}
	}
	if len(objectKeys) == 0 && !markerExists {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "caso não encontrado")
		return
	}
	// D9: SQL primeiro (idempotente): se o Garage falhar no meio, o retry
	// ainda encontra os objetos e repete a limpeza.
	if sqlError := handler.deleteCaseRows(caseID); sqlError != nil {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível apagar os registros do caso")
		return
	}
	if markerExists {
		objectKeys = append(objectKeys, marker)
	}
	for _, key := range objectKeys {
		if deleteError := store.Delete(ctx, key); deleteError != nil {
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível apagar todos os arquivos do caso")
			return
		}
	}
	deletedReceipts, receiptsError := deleteCaseConfirmationReceipts(ctx, store, caseID)
	if receiptsError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível apagar todos os rastros de confirmação do caso")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"caseId":          caseID,
		"deletedObjects":  len(objectKeys) + deletedReceipts,
		"deletedReceipts": deletedReceipts,
	})
}

func deleteCaseConfirmationReceipts(ctx context.Context, store *fileStorage.Repository, caseID string) (int, error) {
	deleted := 0
	for object, listError := range store.ListAll(ctx, caselayout.ConfirmationsPrefix) {
		if listError != nil {
			return deleted, listError
		}
		key := aws.ToString(object.Key)
		var receipt ConfirmationReceipt
		readError := store.ReadJSON(ctx, key, maxReceiptSize, &receipt)
		if fileStorage.IsCorrupt(readError) || readError == nil && receipt.CaseID != caseID {
			continue
		}
		if readError != nil {
			return deleted, readError
		}
		if deleteError := store.Delete(ctx, key); deleteError != nil {
			return deleted, deleteError
		}
		deleted++
	}
	return deleted, nil
}

// deleteCaseRows removes the exams of the case and its patient row (one case
// per patient, so the patient has nothing left once the case is gone).
func (handler Handler) deleteCaseRows(caseID string) error {
	return handler.Database.Transaction(func(transaction *gorm.DB) error {
		if deleteError := transaction.Where("case_id = ?", caseID).Delete(&exams.Exam{}).Error; deleteError != nil {
			return deleteError
		}
		return transaction.Where("case_id = ?", caseID).Delete(&patientfeature.Patient{}).Error
	})
}
