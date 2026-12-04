// Package httpresponse holds the JSON edge of every handler: response
// encoding, the error shape and the write-token check.
package httpresponse

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
)

// MaxRequestBody caps the small JSON request bodies (ids, paths, metadata).
const MaxRequestBody = 64 << 10

func WriteJSON(responseWriter http.ResponseWriter, status int, value any) {
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.WriteHeader(status)
	_ = json.NewEncoder(responseWriter).Encode(value)
}

func WriteError(responseWriter http.ResponseWriter, status int, message string) {
	WriteJSON(responseWriter, status, map[string]string{"error": message})
}

// ErrorMessage reads the message of a WriteError body; "" when body is not one.
func ErrorMessage(body []byte) string {
	var response struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &response)
	return response.Error
}

// RequireWriteToken lets a request write only with "Authorization: Bearer
// <token>". With no token configured writes are disabled (404). It answers the
// refusal itself and reports whether the request may go on.
func RequireWriteToken(responseWriter http.ResponseWriter, request *http.Request, token string) bool {
	if token == "" {
		WriteError(responseWriter, http.StatusNotFound, "operações de escrita desabilitadas")
		return false
	}
	if subtle.ConstantTimeCompare([]byte(request.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
		WriteError(responseWriter, http.StatusUnauthorized, "não autorizado")
		return false
	}
	return true
}
