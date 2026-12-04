// Package upload reads exam uploads: the limits and content types every
// upload route shares, and the multipart "files" reader.
package upload

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/profiling"
)

// MaxFileSize caps one uploaded exam document.
const MaxFileSize = 20 << 20

// MaxRequestFilesSize caps the documents of one multipart request together.
const MaxRequestFilesSize = 50 << 20

// AllowedTypes are the content types accepted for exam uploads.
var AllowedTypes = map[string]bool{
	"application/pdf":    true,
	"application/msword": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true,
	"application/vnd.ms-excel": true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": true,
	"image/jpeg": true,
	"image/png":  true,
}

// File is one uploaded document, read whole.
type File struct {
	Filename    string
	ContentType string
	Size        int64
	SHA256      string
	Data        []byte
}

// Read reads the multipart "files" field, answering the error itself when it
// fails. On success the caller defers request.MultipartForm.RemoveAll().
func Read(responseWriter http.ResponseWriter, request *http.Request) ([]File, bool) {
	defer profiling.Start(request.Context(), "upload.read").End(nil)
	// Room for the non-file fields too (a stored analysis at most).
	request.Body = http.MaxBytesReader(responseWriter, request.Body, MaxRequestFilesSize+caselayout.MaxAnalysisSize+(1<<20))
	if errorValue := request.ParseMultipartForm(MaxFileSize); errorValue != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "arquivos excedem o limite ou são inválidos")
		return nil, false
	}
	headers := request.MultipartForm.File["files"]
	if len(headers) == 0 {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "envie ao menos um arquivo no campo files")
		return nil, false
	}
	var totalSize int64
	for _, header := range headers {
		if !AllowedTypes[header.Header.Get("Content-Type")] {
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "tipo de arquivo não permitido: "+header.Filename)
			return nil, false
		}
		if header.Size > MaxFileSize {
			httpresponse.WriteError(responseWriter, http.StatusRequestEntityTooLarge, fmt.Sprintf("arquivo excede o limite de %d MB: %s", MaxFileSize>>20, header.Filename))
			return nil, false
		}
		totalSize += header.Size
	}
	if totalSize > MaxRequestFilesSize {
		httpresponse.WriteError(responseWriter, http.StatusRequestEntityTooLarge, fmt.Sprintf("o conjunto de arquivos excede o limite de %d MB", MaxRequestFilesSize>>20))
		return nil, false
	}
	files := make([]File, 0, len(headers))
	for _, header := range headers {
		data, errorValue := readHeader(header)
		if errorValue != nil {
			request.MultipartForm.RemoveAll()
			httpresponse.WriteError(responseWriter, http.StatusBadRequest, "não foi possível ler um dos arquivos")
			return nil, false
		}
		files = append(files, File{Filename: header.Filename, ContentType: header.Header.Get("Content-Type"), Size: header.Size, SHA256: SHA256Hex(data), Data: data})
	}
	return files, true
}

func readHeader(header *multipart.FileHeader) ([]byte, error) {
	file, errorValue := header.Open()
	if errorValue != nil {
		return nil, errorValue
	}
	defer file.Close()
	return io.ReadAll(file)
}

// SHA256Hex is the hex SHA-256 that identifies a document.
func SHA256Hex(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
