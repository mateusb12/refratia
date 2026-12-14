package dropzone

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBatchIDRoundTrip(t *testing.T) {
	if !ValidBatchID(NewBatchID(time.Now())) {
		t.Fatal("generated batch id must validate")
	}
	for _, id := range []string{"case-20261214T000000Z-abcdef12", "dropzone-bad-abcdef12", "dropzone-20261214T000000Z-abcdef1", ""} {
		if ValidBatchID(id) {
			t.Errorf("ValidBatchID(%q) = true, want false", id)
		}
	}
}

func TestIsBatchObject(t *testing.T) {
	id := NewBatchID(time.Now())
	for key, want := range map[string]bool{
		BatchPrefix(id) + "x-a.pdf":        true,
		BatchPrefix(id):                    false,
		BatchPrefix(id) + BatchFile:        false,
		"refratia/cases/case-x/a.pdf":      false,
		BatchPrefix(id) + "../other/a.pdf": false,
	} {
		if got := IsBatchObject(id, key); got != want {
			t.Errorf("IsBatchObject(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestConfirmRejectsForeignPath(t *testing.T) {
	handler := Handler{WriteToken: "t"}
	body := `{"batchId":"` + NewBatchID(time.Now()) + `","patientName":"Paciente","files":[{"filename":"a.pdf","path":"refratia/cases/case-x/a.pdf"}]}`

	authorized := httptest.NewRequest(http.MethodPost, "/api/dropzone/confirm", strings.NewReader(body))
	authorized.Header.Set("Authorization", "Bearer t")
	recorder := httptest.NewRecorder()
	handler.ServeConfirm(recorder, authorized)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("foreign path: status %d, want 400", recorder.Code)
	}

	anonymous := httptest.NewRequest(http.MethodPost, "/api/dropzone/confirm", strings.NewReader(body))
	recorder = httptest.NewRecorder()
	handler.ServeConfirm(recorder, anonymous)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want 401", recorder.Code)
	}
}
