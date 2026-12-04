package exams

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/database"
	"refratia/backend/src/shared/fileStorage/memstore"
	"refratia/backend/src/shared/testenv"
)

// A row whose object is already gone from storage is still removable, and
// rows of another bucket are neither listed nor touched.
func TestExamsAgainstDatabase(t *testing.T) {
	testenv.RequireIsolated(t)
	opened, err := database.Open(context.Background(), database.ConfigFromEnv())
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	db := opened.Gorm
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	const caseID = "case-20260101T000000Z-0e0e0e0e"
	gone := caselayout.CaseObjectKey(caseID, "gone.pdf")
	present := caselayout.CaseObjectKey(caseID, "present.pdf")
	elsewhere := caselayout.CaseObjectKey(caseID, "elsewhere.pdf")
	t.Cleanup(func() { db.Where("case_id = ?", caseID).Delete(&Exam{}) })
	db.Where("case_id = ?", caseID).Delete(&Exam{})
	row := func(bucket, key string) Exam {
		return Exam{CaseID: caseID, PatientName: "A", Filename: "f", ExamType: Unclassified, ContentType: "application/pdf", Bucket: bucket, ObjectKey: key, Size: 1}
	}
	rows := []Exam{row("test", gone), row("test", present), row("other", elsewhere)}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	repository, store := memstore.New() // bucket "test"
	store.Set(caselayout.MarkerKey(caseID), []byte(`{"source_files":[{"path":"`+gone+`"}]}`))
	store.Set(present, []byte("pdf"))
	handler := Handler{Database: db, Storage: repository, WriteToken: "t"}
	serve := func(method, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/api/exams", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer t")
		recorder := httptest.NewRecorder()
		handler.ServeExams(recorder, request)
		return recorder
	}
	listed := func() map[string]bool {
		recorder := serve(http.MethodGet, "")
		var listing struct {
			Exams []struct{ Path, CaseID string }
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
			t.Fatal(recorder.Body.String())
		}
		paths := map[string]bool{}
		for _, exam := range listing.Exams {
			if exam.CaseID == caseID {
				paths[exam.Path] = true
			}
		}
		return paths
	}
	if got := listed(); len(got) != 2 || !got[gone] || !got[present] { // not elsewhere
		t.Fatalf("listed %v", got)
	}

	body, _ := json.Marshal(map[string]string{"caseId": caseID, "path": gone})
	if recorder := serve(http.MethodDelete, string(body)); recorder.Code != http.StatusOK {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if got := listed(); len(got) != 1 || !got[present] {
		t.Fatalf("after delete listed %v", got)
	}
	if marker, _ := store.Object(caselayout.MarkerKey(caseID)); bytes.Contains(marker, []byte(gone)) {
		t.Fatalf("manifest still references the object: %s", marker)
	}
	var other int64
	db.Model(&Exam{}).Where("bucket = ? AND object_key = ?", "other", elsewhere).Count(&other)
	if other != 1 {
		t.Fatalf("other bucket rows = %d", other)
	}
}
