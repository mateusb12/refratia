package httpresponse

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireWriteToken(t *testing.T) {
	for _, test := range []struct {
		name, configured, header string
		allowed                  bool
		status                   int
	}{
		{"writes disabled", "", "Bearer ", false, http.StatusNotFound},
		{"missing header", "secret", "", false, http.StatusUnauthorized},
		{"wrong token", "secret", "Bearer other", false, http.StatusUnauthorized},
		{"no Bearer prefix", "secret", "secret", false, http.StatusUnauthorized},
		{"right token", "secret", "Bearer secret", true, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodDelete, "/", nil)
			if test.header != "" {
				request.Header.Set("Authorization", test.header)
			}
			recorder := httptest.NewRecorder()
			if allowed := RequireWriteToken(recorder, request, test.configured); allowed != test.allowed || recorder.Code != test.status {
				t.Fatalf("allowed=%v status=%d, want %v %d", allowed, recorder.Code, test.allowed, test.status)
			}
		})
	}
}
