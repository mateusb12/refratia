package intake

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"refratia/backend/src/features/examParsers/eyesuite"
	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/httpresponse"
)

// ReadPatientName answers POST /api/intakes/patient-name (one file in "files"
// plus its "examType") with the patient name printed on the exam, read by the
// local OCR. Unlike the analyze identity phase it needs neither the Claude
// engine nor a complete biometry, so a partial batch can be named too.
func ReadPatientName(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	files, uploadsRead := ReadUploads(responseWriter, request)
	if !uploadsRead {
		return
	}
	defer request.MultipartForm.RemoveAll()
	if len(files) != 1 {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "envie um arquivo por vez")
		return
	}
	name, readError := localPatientName(request.Context(), request.FormValue("examType"), files[0].Data)
	if readError != nil || name == "" {
		httpresponse.WriteError(responseWriter, http.StatusUnprocessableEntity, "nome do paciente não localizado no exame")
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{"fullName": name})
}

func localPatientName(requestContext context.Context, examType string, fileData []byte) (string, error) {
	switch examType {
	case examtype.IOLCalculation:
		identity, extractionError := eyesuite.ExtractIdentity(requestContext, fileData)
		if extractionError != nil {
			return "", extractionError
		}
		return strings.TrimSpace(identity.FullName), nil
	case examtype.Pentacam:
		identity, extractionError := pentacam.ExtractIdentity(requestContext, fileData)
		return strings.TrimSpace(identity.FullName), extractionError
	}
	return "", errors.New("exame sem leitura local do nome")
}
