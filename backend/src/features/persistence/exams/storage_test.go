package exams

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage/memstore"
)

// When the object delete fails, the manifest goes back byte for byte (not a
// re-encoding of it), and nothing else changes.
func TestRemoveExamRestoresTheExactManifest(t *testing.T) {
	const caseID = "case-20260101T000000Z-0000000a"
	objectKey := caselayout.CaseObjectKey(caseID, "doc.pdf")
	original := []byte(`{"source_files":[{"path":"` + objectKey + `"}],  "patient":{"full_name":"A"}}`)
	repository, store := memstore.New()
	store.Set(caselayout.MarkerKey(caseID), original)
	store.Set(objectKey, []byte("pdf"))
	store.Fail = func(operation, key string) error {
		if operation == "delete" && key == objectKey {
			return errors.New("garage down")
		}
		return nil
	}

	body, _ := json.Marshal(map[string]string{"caseId": caseID, "path": objectKey})
	request := httptest.NewRequest(http.MethodDelete, "/api/exams", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer t")
	recorder := httptest.NewRecorder()
	Handler{Storage: repository, WriteToken: "t"}.ServeExams(recorder, request)

	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if stored, _ := store.Object(caselayout.MarkerKey(caseID)); !bytes.Equal(stored, original) {
		t.Fatalf("manifest not restored exactly:\n%s\nwant\n%s", stored, original)
	}
	if _, ok := store.Object(objectKey); !ok {
		t.Fatal("object deleted")
	}
}

// A Head failure other than not-found stops before touching anything.
func TestRemoveExamHeadFailureIsBadGateway(t *testing.T) {
	const caseID = "case-20260101T000000Z-0000000b"
	objectKey := caselayout.CaseObjectKey(caseID, "doc.pdf")
	repository, store := memstore.New()
	store.Set(objectKey, []byte("pdf"))
	store.Fail = func(operation, _ string) error {
		if operation == "head" {
			return errors.New("garage down")
		}
		return nil
	}
	body, _ := json.Marshal(map[string]string{"caseId": caseID, "path": objectKey})
	request := httptest.NewRequest(http.MethodDelete, "/api/exams", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer t")
	recorder := httptest.NewRecorder()
	Handler{Storage: repository, WriteToken: "t"}.ServeExams(recorder, request)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if _, ok := store.Object(objectKey); !ok {
		t.Fatal("object deleted")
	}
}
