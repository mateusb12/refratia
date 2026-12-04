package exams

import (
	"net/http"
	"path/filepath"
	"strings"

	"gorm.io/gorm"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
)

// Handler serves /api/exams, /api/exams/download, /api/exams/upload-url and
// /api/exams/confirm.
type Handler struct {
	Database   *gorm.DB
	Storage    *fileStorage.Repository
	WriteToken string
}

func (handler Handler) ServeExams(responseWriter http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		handler.listExams(responseWriter, request)
	case http.MethodDelete:
		handler.removeExam(responseWriter, request)
	default:
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func safeName(name string) string {
	name = strings.ReplaceAll(filepath.Base(name), " ", "-")
	return caselayout.RandomToken() + "-" + name
}
