package intake

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage/memstore"
)

// A storage failure while reading the draft is a 502, never "no draft" (a
// 404 on confirm, a silent 204 on delete).
func TestDraftStorageFailuresAre502(t *testing.T) {
	const intakeID = "intake-20260101T000000Z-0000000a"
	repository, store := memstore.New()
	store.Fail = func(operation, key string) error {
		if operation == "get" && strings.HasPrefix(key, caselayout.DraftPrefix(intakeID)) {
			return errors.New("garage down")
		}
		return nil
	}
	handler := Handler{Storage: repository}

	body, _ := json.Marshal(map[string]string{"intakeId": intakeID})
	confirmed := httptest.NewRecorder()
	handler.ConfirmIntake(confirmed, httptest.NewRequest(http.MethodPost, "/api/intakes/confirm", bytes.NewReader(body)))
	deleted := httptest.NewRecorder()
	handler.DeleteIntake(deleted, httptest.NewRequest(http.MethodDelete, "/api/intakes/"+intakeID, nil))

	for name, recorder := range map[string]*httptest.ResponseRecorder{"confirm": confirmed, "delete": deleted} {
		if recorder.Code != http.StatusBadGateway {
			t.Errorf("%s answered %d %s", name, recorder.Code, recorder.Body)
		}
	}
}
