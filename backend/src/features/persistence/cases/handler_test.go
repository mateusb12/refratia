package cases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage/memstore"
)

func TestServeCasesSkipsOnlyUnusableMarkers(t *testing.T) {
	const good, corrupt, huge, noMarker = "case-20260101T000000Z-0000000a", "case-20260101T000000Z-0000000b", "case-20260101T000000Z-0000000c", "case-20260101T000000Z-0000000d"
	repository, store := memstore.New()
	store.Set(caselayout.MarkerKey(good), []byte(`{"patient":{"full_name":"A"}}`))
	store.Set(caselayout.MarkerKey(corrupt), []byte("{not json"))
	store.Set(caselayout.MarkerKey(huge), []byte(`{"pad":"`+strings.Repeat("x", caselayout.MaxAnalysisSize)+`"}`))
	store.Set(caselayout.CaseObjectKey(noMarker, "doc.pdf"), []byte("pdf"))

	serve := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		Handler{Storage: repository}.ServeCases(recorder, httptest.NewRequest(http.MethodGet, "/api/cases", nil))
		return recorder
	}
	recorder := serve()
	var listed struct {
		Cases []struct{ CaseID string } `json:"cases"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if len(listed.Cases) != 1 || listed.Cases[0].CaseID != good {
		t.Fatalf("listed %+v, want only %s", listed.Cases, good)
	}

	// A storage failure must not look like "no such case".
	store.Fail = func(operation, key string) error {
		if operation == "get" && key == caselayout.MarkerKey(good) {
			return errors.New("garage down")
		}
		return nil
	}
	if recorder := serve(); recorder.Code != http.StatusBadGateway {
		t.Fatalf("storage failure answered %d", recorder.Code)
	}
}

// Files are matched to source_files by SHA-256, not by position; a file
// without its entry is rejected before anything (SQL or storage) is touched.
func TestConfirmRejectsFilesWithoutTheirSourceEntry(t *testing.T) {
	draft := Draft{
		Analysis: map[string]any{"source_files": []any{map[string]any{"sha256": "bb"}, map[string]any{"sha256": "aa"}}},
		Files:    []DraftFile{{Key: "k1", SHA256: "aa"}, {Key: "k2", SHA256: "bb"}},
	}
	sources, err := sourcesBySHA(draft)
	if err != nil || sources["aa"] == nil || sources["aa"]["sha256"] != "aa" {
		t.Fatalf("reordered sources: %v %v", sources, err)
	}
	draft.Files[1].SHA256 = "cc"
	_, err = Confirm(context.Background(), nil, nil, draft)
	var failure *ConfirmError
	if !errors.As(err, &failure) || failure.Status != http.StatusUnprocessableEntity {
		t.Fatalf("got %v", err)
	}
}

func TestDeleteCaseRequiresToken(t *testing.T) {
	request := httptest.NewRequest(http.MethodDelete, "/api/cases/case-20260815T155045Z-da4bf173", nil)
	response := httptest.NewRecorder()
	Handler{WriteToken: "secret"}.ServeCase(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthorized deletion, got %d", response.Code)
	}
}
