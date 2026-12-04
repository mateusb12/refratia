// Package benchmark serves /api/benchmark/extract-fields: the per-field
// extraction results the benchmark compares against ground truth.
package benchmark

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"refratia/backend/src/features/examParsers/eyesuite"
	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/features/examParsers/refractometry"
	"refratia/backend/src/features/examParsers/specularmicroscopy"
	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/features/intake/progressTracking"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/progress"
	"refratia/backend/src/shared/upload"
)

type benchmarkField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit,omitempty"`
	Found bool   `json:"found"`
	Value string `json:"value,omitempty"`
}

type benchmarkFieldsEvent struct {
	Type           string           `json:"type"`
	Percent        int              `json:"percent,omitempty"`
	Message        string           `json:"message,omitempty"`
	ExamType       string           `json:"examType,omitempty"`
	Eye            string           `json:"eye,omitempty"`
	ElapsedMS      int64            `json:"elapsedMs,omitempty"`
	Fields         []benchmarkField `json:"fields,omitempty"`
	Extracted      int              `json:"extracted,omitempty"`
	Total          int              `json:"total,omitempty"`
	Supported      bool             `json:"supported,omitempty"`
	Error          string           `json:"error,omitempty"`
	TaskIdentifier string           `json:"taskId,omitempty"`
	TaskLabel      string           `json:"taskLabel,omitempty"`
	TaskStatus     string           `json:"taskStatus,omitempty"`
	TaskPercent    int              `json:"taskPercent,omitempty"`
}

// benchmarkFilename is the exam a benchmark file is named as. Label is the
// filename label (PENTACAM, EYESUITE…) the page and the events show.
type benchmarkFilename struct {
	Key, Label, Eye string
}

// parseBenchmarkFilename reads the canonical exam filename, else the legacy
// TIPO__LATERALIDADE__… form.
func parseBenchmarkFilename(name string) (benchmarkFilename, error) {
	examKey, eye, ok := examtype.FromFilename(name)
	if !ok {
		parts := strings.Split(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), "__")
		if len(parts) < 3 {
			return benchmarkFilename{}, errors.New("nome fora do padrão TIPO__LATERALIDADE__PACIENTE__DATAHORA")
		}
		exam, known := examtype.FromFilenameLabel(strings.TrimSpace(parts[0]))
		if !known {
			return benchmarkFilename{}, fmt.Errorf("tipo de exame desconhecido no filename: %s", strings.ToUpper(strings.TrimSpace(parts[0])))
		}
		examKey = exam.Key
		eye = strings.ToUpper(strings.TrimSpace(parts[1]))
	}
	switch eye {
	case "OD", "OS", "AO":
	default:
		return benchmarkFilename{}, fmt.Errorf("lateralidade inválida no filename: %s", eye)
	}
	exam, _ := examtype.Lookup(examKey)
	return benchmarkFilename{Key: examKey, Label: exam.FilenameLabel, Eye: eye}, nil
}

func benchmarkValueText(value any) string {
	if typed, ok := value.(float64); ok {
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

func benchmarkValuePresent(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case float64:
		return !math.IsNaN(typed)
	case map[string]any:
		return len(typed) > 0
	case []any:
		return len(typed) > 0
	default:
		return true
	}
}

func benchmarkPathValue(root map[string]any, path []string) (any, bool) {
	var current any = root
	for _, key := range path {
		mapping, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if current, ok = mapping[key]; !ok {
			return nil, false
		}
	}
	return current, benchmarkValuePresent(current)
}

// benchmarkResult collects fields and how many were found.
type benchmarkResult struct {
	fields    []benchmarkField
	extracted int
}

func (result *benchmarkResult) add(key, label, unit string, value any, found bool) {
	field := benchmarkField{Key: key, Label: label, Unit: unit, Found: found}
	if found {
		field.Value = benchmarkValueText(value)
		result.extracted++
	}
	result.fields = append(result.fields, field)
}

// addSpecFields adds every extractionfields field of examKey for each eye of
// the file; eyePayload returns the eye's exam payload.
func (result *benchmarkResult) addSpecFields(examKey, fileEye string, eyePayload func(eye string) map[string]any) {
	for _, eye := range examtype.DocumentEyes(fileEye) {
		payload := eyePayload(eye)
		for _, field := range extractionfields.Fields(examKey) {
			value, found := benchmarkPathValue(payload, field.Path)
			result.add(field.Name+"_"+strings.ToLower(eye), field.Label+" · "+eye, field.Unit, value, found)
		}
	}
}

// addIdentity adds the exam date row and, for devices that print the patient
// (Pentacam, EyeSuite), the name and birth date rows, found or not.
func (result *benchmarkResult) addIdentity(printsPatient bool, fullName, birthDate, examDate string) {
	for _, item := range []struct{ key, label, value string }{
		{"identity.full_name", "Nome do paciente", fullName},
		{"identity.birth_date", "Data de nascimento", birthDate},
		{"identity.exam_date", "Data do exame", examDate},
	} {
		if item.key != "identity.exam_date" && !printsPatient {
			continue
		}
		result.add(item.key, item.label, "", item.value, strings.TrimSpace(item.value) != "")
	}
}

func examEyes(exam map[string]any) func(string) map[string]any {
	return func(eye string) map[string]any {
		eyes, _ := exam["eyes"].(map[string]any)
		payload, _ := eyes[eye].(map[string]any)
		return payload
	}
}

// ExtractFieldsHandler serves /api/benchmark/extract-fields as an NDJSON
// stream of benchmarkFieldsEvent.
func ExtractFieldsHandler(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	files, ok := upload.Read(responseWriter, request)
	if !ok {
		return
	}
	defer request.MultipartForm.RemoveAll()
	if len(files) != 1 {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, "selecione exatamente um arquivo")
		return
	}
	file := files[0]
	meta, nameErr := parseBenchmarkFilename(file.Filename)
	if nameErr != nil {
		httpresponse.WriteError(responseWriter, http.StatusBadRequest, nameErr.Error())
		return
	}
	stream, ok := progressTracking.NewStream(responseWriter)
	if !ok {
		httpresponse.WriteError(responseWriter, http.StatusInternalServerError, "stream de progresso indisponível")
		return
	}

	// The parsers report progress from concurrent page workers: the active
	// task changes under mutex so its start/finish lines stay in order.
	var mutex sync.Mutex
	activeTask, activeLabel := "", ""
	write := func(event benchmarkFieldsEvent) {
		event.ExamType, event.Eye = meta.Label, meta.Eye
		stream.Send(event)
	}
	task := func(identifier, label, status string, percent int) {
		write(benchmarkFieldsEvent{Type: progress.EventTaskProgress, TaskIdentifier: identifier, TaskLabel: label, TaskStatus: status, TaskPercent: percent})
	}
	finishTask := func(status string) {
		if activeTask != "" {
			task(activeTask, activeLabel, status, 100)
			activeTask, activeLabel = "", ""
		}
	}
	emitLocked := func(event benchmarkFieldsEvent) {
		switch event.Type {
		case progress.EventResult:
			finishTask(progress.TaskStatusCompleted)
		case progress.EventError:
			finishTask(progress.TaskStatusFailed)
		}
		write(event)
	}
	emit := func(event benchmarkFieldsEvent) {
		mutex.Lock()
		defer mutex.Unlock()
		emitLocked(event)
	}
	requestContext := progress.WithReporter(request.Context(), func(event progress.Event) {
		mutex.Lock()
		defer mutex.Unlock()
		// Each new parser progress message is a task of the page's checklist.
		if identifier := "stage:" + event.Stage + ":" + event.Message; event.Type == progress.EventProgress && event.Message != "" && identifier != activeTask {
			finishTask(progress.TaskStatusCompleted)
			activeTask, activeLabel = identifier, event.Message
			task(activeTask, activeLabel, progress.TaskStatusRunning, 0)
		}
		emitLocked(benchmarkFieldsEvent{
			Type: event.Type, Percent: event.Percent, Message: event.Message,
			TaskIdentifier: event.TaskIdentifier, TaskLabel: event.TaskLabel, TaskStatus: event.TaskStatus, TaskPercent: event.TaskPercent,
		})
	})
	requestContext = progress.WithFilename(requestContext, file.Filename)
	parserContext := progress.WithRange(requestContext, 7, 96)
	fail := func(message string) { emit(benchmarkFieldsEvent{Type: progress.EventError, Error: message}) }
	running := func(message string) {
		emit(benchmarkFieldsEvent{Type: progress.EventProgress, Percent: 7, Message: message})
	}
	started := time.Now()
	done := func(result benchmarkResult, message string) {
		emit(benchmarkFieldsEvent{
			Type: progress.EventResult, Percent: 100, Message: fmt.Sprintf("%d/%d campos extraídos%s", result.extracted, len(result.fields), message),
			ElapsedMS: time.Since(started).Milliseconds(), Fields: result.fields, Extracted: result.extracted, Total: len(result.fields), Supported: true,
		})
	}
	isPDF := file.ContentType == "application/pdf"

	emit(benchmarkFieldsEvent{Type: progress.EventProgress, Percent: 3, Message: fmt.Sprintf("Filename → %s %s", meta.Label, meta.Eye)})
	switch meta.Key {
	case examtype.Pentacam:
		if meta.Eye == "AO" {
			fail("Pentacam precisa usar lateralidade OD ou OS")
			return
		}
		if !isPDF {
			fail("Pentacam precisa ser PDF")
			return
		}
		running("Executando parser Pentacam " + meta.Eye)
		// The identity is read before the slow page-by-page extraction:
		// streamed first so the page shows it while the rest runs.
		identity, identityErr := pentacam.ExtractIdentity(requestContext, file.Data)
		var identityFields benchmarkResult
		identityFields.addIdentity(true, identity.FullName, identity.BirthDateRaw, identity.ExamDateRaw)
		identityEvent := benchmarkFieldsEvent{Type: progress.EventFields, Fields: identityFields.fields, Extracted: identityFields.extracted,
			Total: len(extractionfields.Fields(meta.Key)) + len(identityFields.fields), Supported: true}
		if identityErr != nil {
			identityEvent.Message = "identidade não lida: " + identityErr.Error()
		}
		emit(identityEvent)
		exam, err := pentacam.ExtractPDF(parserContext, file.Data)
		if err != nil {
			fail(err.Error())
			return
		}
		var result benchmarkResult
		result.addSpecFields(meta.Key, meta.Eye, func(string) map[string]any { return exam })
		result.fields, result.extracted = append(result.fields, identityFields.fields...), result.extracted+identityFields.extracted
		done(result, " pelo parser do fluxo normal")

	case examtype.IOLCalculation:
		if !isPDF {
			fail("EyeSuite precisa ser PDF")
			return
		}
		running("Executando parser EyeSuite")
		bundle, err := eyesuite.ExtractPDF(parserContext, file.Data)
		if err != nil {
			fail(err.Error())
			return
		}
		var result benchmarkResult
		result.addSpecFields(meta.Key, "AO", examEyes(bundle.Exam))
		identity := eyesuite.Identity{}
		if bundle.Identity != nil {
			identity = *bundle.Identity
		}
		result.addIdentity(true, identity.FullName, identity.BirthDateRaw, identity.TimestampRaw)
		done(result, " pelo parser do fluxo normal")

	case examtype.Refractometry:
		running("Executando o mesmo parser local de refratometria do fluxo normal")
		read := refractometry.ExtractImage
		if isPDF {
			read = refractometry.ExtractPDF
		}
		exam, err := read(parserContext, file.Data)
		if err != nil {
			fail(fmt.Sprintf("parser local de refratometria: %v", err))
			return
		}
		var result benchmarkResult
		result.addSpecFields(meta.Key, meta.Eye, examEyes(exam))
		timestamp, _ := exam["exam_datetime"].(string)
		result.addIdentity(false, "", "", timestamp)
		done(result, " pelo parser do fluxo normal")

	case examtype.Specular:
		running("Executando extrator local de microscopia especular")
		extracted, err := specularmicroscopy.Extract(parserContext, file.Data)
		var result benchmarkResult
		switch {
		case errors.Is(err, specularmicroscopy.ErrNoClinicalData):
			result.addSpecFields(meta.Key, meta.Eye, examEyes(nil))
			done(result, "; conteúdo clínico não encontrado")
		case err != nil:
			fail(err.Error())
		default:
			result.addSpecFields(meta.Key, meta.Eye, examEyes(extracted.Exam))
			result.addIdentity(false, "", "", extracted.ExamDateTime)
			done(result, "; conteúdo clínico lido do JPEG")
		}

	default:
		emit(benchmarkFieldsEvent{
			Type: progress.EventResult, Percent: 100, ElapsedMS: time.Since(started).Milliseconds(),
			Message: "Tipo identificado pelo filename; benchmark de extração ainda não configurado",
		})
	}
}
