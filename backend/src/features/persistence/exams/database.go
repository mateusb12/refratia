package exams

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
)

// Exam is one (document, eye) of a case: the searchable metadata and the
// pointer to the file in Garage. The exam contents never live in PostgreSQL.
type Exam struct {
	ID          uint   `gorm:"primaryKey"`
	PatientID   *uint  `gorm:"index"`
	CaseID      string `gorm:"not null;index"`
	PatientName string `gorm:"not null;index"`
	Filename    string `gorm:"not null"`
	ExamType    string `gorm:"not null;default:'unclassified';index"`
	Eye         string `gorm:"not null;default:'';index;uniqueIndex:idx_exams_object_eye,priority:2"`
	ContentType string `gorm:"not null"`
	Bucket      string `gorm:"not null"`
	ObjectKey   string `gorm:"not null;uniqueIndex:idx_exams_object_eye,priority:1"`
	Size        int64  `gorm:"not null"`
	Referenced  bool   `gorm:"not null;index"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Migrate creates/updates the exams table. One row per (document, eye): the
// former UNIQUE(object_key) is replaced by UNIQUE(object_key, eye).
func Migrate(db *gorm.DB) error {
	if err := db.Exec(`DROP INDEX IF EXISTS idx_exams_object_key`).Error; err != nil {
		return err
	}
	if err := db.AutoMigrate(&Exam{}); err != nil {
		return err
	}
	return db.Exec(`UPDATE exams SET exam_type = ? WHERE exam_type = ''`, Unclassified).Error
}

// Unclassified is the exam_type of a document of no known exam (e.g. one
// uploaded by hand without a type); exam_type is never "".
const Unclassified = "unclassified"

// TypeKey is the exam_type stored for a filename label or contract key.
func TypeKey(value string) string {
	if exam, ok := examtype.Resolve(value); ok {
		return exam.Key
	}
	return Unclassified
}

// UpsertRows writes one row per (document, eye), idempotent on
// UNIQUE(object_key, eye). created_at (the /api/exams lastModified) keeps the
// first confirm: a re-confirm of the same document does not move it.
func UpsertRows(transaction *gorm.DB, rows []Exam) error {
	if len(rows) == 0 {
		return nil
	}
	return transaction.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "object_key"}, {Name: "eye"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"patient_id", "case_id", "patient_name", "filename", "exam_type",
			"content_type", "bucket", "size", "referenced",
		}),
	}).Create(&rows).Error
}

func (handler Handler) ServeConfirm(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !httpresponse.RequireWriteToken(responseWriter, request, handler.WriteToken) {
		return
	}

	var payload struct {
		CaseID      string `json:"caseId"`
		Path        string `json:"path"`
		Filename    string `json:"filename"`
		ContentType string `json:"contentType"`
		Size        int64  `json:"size"`
	}
	if decodeError := json.NewDecoder(io.LimitReader(request.Body, httpresponse.MaxRequestBody)).Decode(&payload); decodeError != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "payload inválido")
		return
	}
	if !caselayout.ValidCaseID(payload.CaseID) || !caselayout.IsCaseObject(payload.CaseID, payload.Path) {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivo inválido")
		return
	}

	store := handler.Storage
	head, headError := store.Head(request.Context(), payload.Path)
	if headError != nil {
		httpresponse.WriteError(responseWriter, http.StatusNotFound, "arquivo não encontrado no Garage")
		return
	}

	var existing Exam
	lookup := handler.Database.Where("object_key = ?", payload.Path).First(&existing)
	if lookup.Error == nil {
		writeExamJSON(responseWriter, existing)
		return
	}
	if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "não foi possível consultar o exame")
		return
	}

	// revert removes the just-uploaded object when it cannot be committed,
	// but never one the case manifest references (referenced is set once the
	// manifest has been read).
	referenced := false
	revert := func(status int, message string) {
		if referenced {
			httpresponse.WriteError(responseWriter, status, message+"; arquivo mantido")
			return
		}
		store.Cleanup(request.Context(), []string{payload.Path})
		httpresponse.WriteError(responseWriter, status, message+"; arquivo revertido")
	}

	metadata, manifestErr := examMetadataFromManifest(request.Context(), store, payload.CaseID, payload.Path)
	if manifestErr != nil {
		if fileStorage.IsNotFound(manifestErr) {
			revert(http.StatusNotFound, "caso não encontrado")
		} else {
			// Cannot prove the object is unreferenced: delete nothing.
			httpresponse.WriteError(responseWriter, http.StatusBadGateway, "não foi possível ler o caso; arquivo mantido")
		}
		return
	}
	referenced = metadata.referenced
	if _, _, _, identityErr := patientfeature.IdentityFromAnalysis(metadata.analysis); identityErr != nil {
		revert(http.StatusUnprocessableEntity, "paciente do caso sem nome ou data de nascimento confiáveis")
		return
	}

	// A hand-uploaded (unreferenced) document has no exam and no eye: the
	// page lists it as "Não processado".
	examType, eye := metadata.examType, metadata.eye
	filename := filepath.Base(strings.TrimSpace(payload.Filename))
	if filename == "." || filename == "" {
		filename = filepath.Base(payload.Path)
	}
	size := payload.Size
	if head.ContentLength != nil {
		size = *head.ContentLength
	}
	contentType := payload.ContentType
	if contentType == "" {
		contentType = aws.ToString(head.ContentType)
	}

	var records []Exam
	transactionError := handler.Database.Transaction(func(transaction *gorm.DB) error {
		patient, upsertError := patientfeature.UpsertFromAnalysis(transaction, metadata.analysis, payload.CaseID)
		if upsertError != nil {
			return upsertError
		}
		for _, rowEye := range examtype.DocumentEyes(eye) {
			records = append(records, Exam{
				CaseID:      payload.CaseID,
				PatientID:   &patient.ID,
				PatientName: metadata.patientName,
				Filename:    filename,
				ExamType:    TypeKey(examType),
				Eye:         rowEye,
				ContentType: contentType,
				Bucket:      store.Bucket,
				ObjectKey:   payload.Path,
				Size:        size,
				Referenced:  metadata.referenced,
			})
		}
		return UpsertRows(transaction, records)
	})
	if transactionError != nil {
		if errors.Is(transactionError, patientfeature.ErrIdentity) {
			revert(http.StatusUnprocessableEntity, "paciente do caso sem nome ou data de nascimento confiáveis")
		} else {
			revert(http.StatusInternalServerError, "não foi possível salvar os metadados")
		}
		return
	}

	writeExamJSON(responseWriter, records[0])
}

type manifestExamMetadata struct {
	patientName string
	examType    string
	eye         string
	referenced  bool
	analysis    map[string]any
}

func examMetadataFromManifest(ctx context.Context, store *fileStorage.Repository, caseID, path string) (manifestExamMetadata, error) {
	analysis, err := caselayout.LoadMarker(ctx, store, caseID)
	if err != nil {
		return manifestExamMetadata{}, err
	}
	result := manifestExamMetadata{analysis: analysis}
	if patient, ok := analysis["patient"].(map[string]any); ok {
		result.patientName, _ = patient["full_name"].(string)
	}
	ClassifySourceFiles(analysis)
	sourceFiles, _ := analysis["source_files"].([]any)
	for _, raw := range sourceFiles {
		file, _ := raw.(map[string]any)
		if filePath, _ := file["path"].(string); filePath != path {
			continue
		}
		result.examType, _ = file["exam"].(string)
		result.eye, _ = file["eye"].(string)
		result.referenced = true
		break
	}
	return result, nil
}

func writeExamJSON(responseWriter http.ResponseWriter, record Exam) {
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"id":        record.ID,
		"caseId":    record.CaseID,
		"objectKey": record.ObjectKey,
		"filename":  record.Filename,
		"exam":      record.ExamType,
		"eye":       record.Eye,
	})
}
