// Package app composes the HTTP server: it builds each feature's handlers from
// explicit dependencies and wires them to the routes the frontend calls.
package app

import (
	"fmt"
	"net/http"
	"slices"

	"gorm.io/gorm"

	"refratia/backend/src/features/intake"
	"refratia/backend/src/features/intake/benchmark"
	"refratia/backend/src/features/intake/progressTracking"
	"refratia/backend/src/features/persistence/cases"
	"refratia/backend/src/features/persistence/dropzone"
	"refratia/backend/src/features/persistence/exams"
	"refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/httpresponse"
)

// Migrate creates or updates the tables of every feature.
func Migrate(db *gorm.DB) error {
	for _, migrate := range []func(*gorm.DB) error{patient.Migrate, exams.Migrate, progressTracking.Migrate} {
		if err := migrate(db); err != nil {
			return err
		}
	}
	return nil
}

// Routes returns the full API, wrapped in CORS.
func Routes(db *gorm.DB, store *fileStorage.Repository, settings config.Config, ready func() bool) http.Handler {
	caseHandler := cases.Handler{Database: db, Storage: store, WriteToken: settings.WriteToken}
	examHandler := exams.Handler{Database: db, Storage: store, WriteToken: settings.WriteToken}
	intakeHandler := intake.Handler{Database: db, Storage: store, OpenAI: settings.OpenAI, Claude: settings.Claude}
	runs := progressTracking.Handler{Database: db, Storage: store, AppCommit: settings.AppCommit}
	dropzoneHandler := dropzone.Handler{Storage: store, WriteToken: settings.WriteToken}

	router := http.NewServeMux()
	router.HandleFunc("/health", healthHandler)
	router.HandleFunc("/ready", readinessHandler(ready))
	router.HandleFunc("/api/cases", caseHandler.ServeCases)
	router.HandleFunc("/api/cases/", caseHandler.ServeCase)
	router.HandleFunc("/api/exams/download", examHandler.ServeDownload)
	router.HandleFunc("/api/exams", examHandler.ServeExams)
	router.HandleFunc("/api/exams/upload-url", examHandler.ServeUploadURL)
	router.HandleFunc("/api/exams/confirm", examHandler.ServeConfirm)
	router.HandleFunc("/api/dropzone", dropzoneHandler.ServeList)
	router.HandleFunc("/api/dropzone/download", dropzoneHandler.ServeDownload)
	router.HandleFunc("/api/dropzone/upload-url", dropzoneHandler.ServeUploadURL)
	router.HandleFunc("/api/dropzone/confirm", dropzoneHandler.ServeConfirm)
	router.HandleFunc("/api/file-checkpoints/check", intakeHandler.CheckFileCheckpoints)
	router.HandleFunc("/api/intakes/analyze", analyzeRoute(runs, intakeHandler.AnalyzeIntake))
	router.HandleFunc("/api/intakes/engines", intakeHandler.ExtractionEngines)
	router.HandleFunc("/api/intakes/inspect", runs.Audit(progressTracking.KindInspect, intake.InspectIntakeHandler))
	router.HandleFunc("/api/intakes/patient-name", runs.Audit(progressTracking.KindIdentity, intake.ReadPatientName))
	router.HandleFunc("/api/benchmark/extract-fields", benchmark.ExtractFieldsHandler)
	router.HandleFunc("/api/intakes/anonymization/approve", intakeHandler.ApproveAnonymization)
	router.HandleFunc("/api/intakes/confirm", runs.Audit(progressTracking.KindConfirm, intakeHandler.ConfirmIntake))
	router.HandleFunc("/api/intakes/runs/", runs.ServeRun)
	router.HandleFunc("/api/intakes/", intakeHandler.DeleteIntake)
	return cors(settings.CORSOrigins, router)
}

func readinessHandler(ready func() bool) http.HandlerFunc {
	return func(responseWriter http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			responseWriter.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		if ready != nil && ready() {
			responseWriter.WriteHeader(http.StatusNoContent)
			return
		}
		responseWriter.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(responseWriter, `{"ready":false}`)
	}
}

// analyzeRoute audits each phase of /api/intakes/analyze under its own kind:
// only the extraction is a detached, reconnectable "analyze" run.
func analyzeRoute(runs progressTracking.Handler, analyze http.HandlerFunc) http.HandlerFunc {
	byPhase := map[string]http.HandlerFunc{
		"":          runs.Audit(progressTracking.KindAnalyze, analyze),
		"identity":  runs.Audit(progressTracking.KindIdentity, analyze),
		"anonymize": runs.Audit(progressTracking.KindAnonymize, analyze),
	}
	return func(responseWriter http.ResponseWriter, request *http.Request) {
		audited, ok := byPhase[request.URL.Query().Get("phase")]
		if !ok {
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "fase inválida")
			return
		}
		audited(responseWriter, request)
	}
}

func healthHandler(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	responseWriter.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(responseWriter, "hello world")
}

func cors(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if origin := request.Header.Get("Origin"); slices.Contains(origins, origin) {
			responseWriter.Header().Set("Access-Control-Allow-Origin", origin)
			responseWriter.Header().Set("Vary", "Origin")
		}
		responseWriter.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		responseWriter.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if request.Method == http.MethodOptions {
			responseWriter.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(responseWriter, request)
	})
}
