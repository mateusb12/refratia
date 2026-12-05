package intake

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/upload"
)

type UploadedFile struct {
	Metadata   FileMetadata
	Data       []byte
	Anonymized bool
	// ApprovedSHA256: the SHA-256 the operator approved for this anonymized
	// copy; Claude Vision sends Data only when it still hashes to it.
	ApprovedSHA256 string
}

// ReadUploads reads the multipart "files" field (upload.Read), answering the
// error itself when it fails. On success the caller defers
// request.MultipartForm.RemoveAll().
func ReadUploads(responseWriter http.ResponseWriter, request *http.Request) ([]UploadedFile, bool) {
	read, ok := upload.Read(responseWriter, request)
	if !ok {
		return nil, false
	}
	files := make([]UploadedFile, len(read))
	for index, file := range read {
		files[index] = UploadedFile{
			Metadata: FileMetadata{Filename: file.Filename, ContentType: file.ContentType, Size: file.Size, SHA256: file.SHA256},
			Data:     file.Data,
		}
	}
	return files, true
}

func intakeMetadata(files []UploadedFile) []FileMetadata {
	result := make([]FileMetadata, len(files))
	for index, file := range files {
		result[index] = file.Metadata
	}
	return result
}

// enrichSourceFiles writes source_files (one entry per upload, in order) and
// the envelope defaults once extraction is done.
func enrichSourceFiles(analysis map[string]any, files []UploadedFile) {
	extracted, _ := analysis["source_files"].([]any)
	sources := make([]any, 0, len(files))
	for index, file := range files {
		source := findSource(extracted, file.Metadata.Filename)
		source["index"] = index
		source["path"] = file.Metadata.Filename
		source["type"] = file.Metadata.ContentType
		source["size_bytes"] = file.Metadata.Size
		source["sha256"] = file.Metadata.SHA256
		sources = append(sources, source)
	}
	analysis["source_files"] = sources
	if _, ok := analysis["schema_version"]; !ok {
		analysis["schema_version"] = "1.0"
	}
	if _, ok := analysis["generated_on"]; !ok {
		analysis["generated_on"] = time.Now().Format("2006-01-02")
	}
	if _, ok := analysis["language"]; !ok {
		analysis["language"] = "pt-BR"
	}
}

func findSource(sources []any, filename string) map[string]any {
	for _, item := range sources {
		source, ok := item.(map[string]any)
		if !ok {
			continue
		}
		path, _ := source["path"].(string)
		name, _ := source["filename"].(string)
		if filepath.Base(path) == filename || name == filename {
			return source
		}
	}
	return map[string]any{}
}

// validateStoredAnalysis checks that a draft's analysis describes exactly its
// stored files.
func validateStoredAnalysis(analysis map[string]any, files []FileMetadata) error {
	sources, ok := analysis["source_files"].([]any)
	if !ok || len(sources) != len(files) {
		return errors.New("os arquivos não correspondem ao JSON analisado")
	}
	for index, file := range files {
		source, ok := sources[index].(map[string]any)
		if !ok || source["sha256"] != file.SHA256 || filepath.Base(fmt.Sprint(source["path"])) != file.Filename || !strings.HasPrefix(file.Key, caselayout.DraftsPrefix) {
			return errors.New("os arquivos não correspondem ao JSON analisado")
		}
	}
	return nil
}
