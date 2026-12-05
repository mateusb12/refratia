package intake

// Claude Vision: an optional, alternative extraction engine. It reads only
// anonymized PDFs produced by the local Go gate, asks Claude
// for the spec fields the app can store, validates the answer and writes it
// into the same analysis shape the OCR engine produces. Identity is never sent
// to Claude: it is attached afterwards, read by the local OCR from the original
// EyeSuite document or, when given, typed by the operator.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"refratia/backend/src/features/examParsers/eyesuite"
	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/examdate"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/httpresponse"
	"refratia/backend/src/shared/parallelwork"
	progress "refratia/backend/src/shared/progress"
	"refratia/backend/src/shared/upload"
)

// ClaudeVisionStatus is what the upload UI needs to enable the engine.
type ClaudeVisionStatus struct {
	Available bool   `json:"available"`
	Mode      string `json:"mode,omitempty"` // "live" | "fixture"
	Model     string `json:"model,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func claudeVisionStatus(claude config.Claude) ClaudeVisionStatus {
	if claude.Fixture != "" {
		if _, err := os.Stat(claude.Fixture); err != nil {
			return ClaudeVisionStatus{Reason: "CLAUDE_VISION_FIXTURE aponta para um arquivo inexistente"}
		}
		return ClaudeVisionStatus{Available: true, Mode: "fixture", Model: claude.Model}
	}
	if claude.APIKey == "" {
		return ClaudeVisionStatus{Reason: "ANTHROPIC_API_KEY não configurada no backend"}
	}
	return ClaudeVisionStatus{Available: true, Mode: "live", Model: claude.Model}
}

// ExtractionEngines: GET /api/intakes/engines.
func (handler Handler) ExtractionEngines(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	httpresponse.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"ocr":    map[string]any{"available": true},
		"claude": claudeVisionStatus(handler.Claude),
	})
}

// LocalIdentity is the patient identity optionally typed by the operator. It is attached
// to the analysis after extraction and never sent to Claude.
type LocalIdentity struct {
	FullName  string
	BirthDate string // YYYY-MM-DD
}

// claudeMeasurement / claudeFileResult are the structured output Claude must return.
type claudeMeasurement struct {
	Eye     string   `json:"eye"`
	Field   string   `json:"field"`
	Status  string   `json:"status"` // read | printed_dash | unreadable
	Value   *float64 `json:"value"`
	Text    *string  `json:"text"`
	Printed string   `json:"printed"`
	Unit    *string  `json:"unit"`
	Page    int      `json:"page"`
}

type claudeFileResult struct {
	ExamType        string              `json:"exam_type"`
	Device          *string             `json:"device"`
	PrintedExamDate *string             `json:"printed_exam_date"`
	Measurements    []claudeMeasurement `json:"measurements"`
	Usage           anthropic.Usage     `json:"-"` // billing, not part of Claude's answer
}

// claudePricesPerMTok: USD per million tokens {input, output, cache read},
// Anthropic first-party rates (claude-api skill table cached 2026-11-03). Cache
// writes bill 1.25x input (5 min TTL). ponytail: hardcoded; update when prices change.
var claudePricesPerMTok = map[string][3]float64{
	"claude-sonnet-5-5": {2, 10, 0.10},
	"claude-opus-5-5":   {4, 20, 0.20},
	"claude-fable-5-2":  {8, 40, 0.20},
	"claude-haiku-5-5":  {0.10, 0.50, 0.01},
}

// claudeUsageSummary totals the per-file usage and prices it. priced=false when
// the model has no known price (tokens are still reported).
func claudeUsageSummary(model, mode string, results []claudeFileResult) map[string]any {
	var input, output, cacheWrite, cacheRead int64
	for _, result := range results {
		input += result.Usage.InputTokens
		output += result.Usage.OutputTokens
		cacheWrite += result.Usage.CacheCreationInputTokens
		cacheRead += result.Usage.CacheReadInputTokens
	}
	summary := map[string]any{
		"model": model, "mode": mode, "documents": len(results),
		"input_tokens": input, "output_tokens": output,
		"cache_creation_input_tokens": cacheWrite, "cache_read_input_tokens": cacheRead,
	}
	price, priced := claudePricesPerMTok[model]
	summary["priced"] = priced || mode == "fixture"
	if mode == "fixture" {
		summary["cost_usd"] = 0.0 // recorded answer replayed, no API call
	} else if priced {
		summary["cost_usd"] = (float64(input)*price[0] + float64(cacheWrite)*price[0]*1.25 + float64(cacheRead)*price[2] + float64(output)*price[1]) / 1e6
	}
	return summary
}

func nullable(schema map[string]any) map[string]any {
	return map[string]any{"anyOf": []any{schema, map[string]any{"type": "null"}}}
}

func claudeResultSchema(examKey string) map[string]any {
	names := []any{}
	for _, field := range extractionfields.Fields(examKey) {
		names = append(names, field.Name)
	}
	examTypes := []any{"other"}
	for _, exam := range examtype.All {
		if claudeVisionSupports(exam.Key) {
			examTypes = append(examTypes, exam.Key)
		}
	}
	measurement := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"eye", "field", "status", "value", "text", "printed", "unit", "page"},
		"properties": map[string]any{
			"eye":     map[string]any{"type": "string", "enum": []any{"OD", "OS"}},
			"field":   map[string]any{"type": "string", "enum": names},
			"status":  map[string]any{"type": "string", "enum": []any{"read", "printed_dash", "unreadable"}},
			"value":   nullable(map[string]any{"type": "number"}),
			"text":    nullable(map[string]any{"type": "string"}),
			"printed": map[string]any{"type": "string"},
			"unit":    nullable(map[string]any{"type": "string"}),
			"page":    map[string]any{"type": "integer"},
		},
	}
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"exam_type", "device", "printed_exam_date", "measurements"},
		"properties": map[string]any{
			"exam_type":         map[string]any{"type": "string", "enum": examTypes},
			"device":            nullable(map[string]any{"type": "string"}),
			"printed_exam_date": nullable(map[string]any{"type": "string"}),
			"measurements":      map[string]any{"type": "array", "items": measurement},
		},
	}
}

func claudePrompt(examKey string) string {
	var catalog strings.Builder
	for _, field := range extractionfields.Fields(examKey) {
		unit := field.Unit
		if unit == "" {
			unit = "-"
		}
		fmt.Fprintf(&catalog, "- %s [%s, unit %s]: %s\n", field.Name, field.Kind, unit, examSpecs[examKey].claudeHints[field.Name])
	}
	return fmt.Sprintf(`You are transcribing an anonymized ophthalmology report. The operator classified it as %q.

Return exam_type (what the document really is), device, printed_exam_date (the exam date and time EXACTLY as printed, no reformatting) and one measurement per field and eye listed below. Nothing else.

Fields:
%s
Rules:
- Transcribe, never compute, infer or copy a value from another field, eye or document.
- eye: OD = right / Direito / R, OS = left / Esquerdo / L / OE, as printed on the page.
- read: value = the printed number as a JSON number with its sign and every printed decimal (decimal comma becomes a dot); for text fields put the text in text and value null.
- printed_dash: the field is printed as a dash or blank placeholder (e.g. TKC "-"). value and text null.
- unreadable: the field exists but cannot be read with certainty. value and text null.
- A field not present in the document: omit it.
- printed: the raw printed characters of that cell; unit: the printed unit or null; page: 1-based page number.`, examKey, catalog.String())
}

func requestClaudeFile(ctx context.Context, claude config.Claude, file UploadedFile, examKey string) (claudeFileResult, error) {
	client := anthropic.NewClient(option.WithAPIKey(claude.APIKey))
	stream := client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:     claude.Model,
		MaxTokens: 32000,
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortHigh,
			Format: anthropic.JSONOutputFormatParam{Schema: claudeResultSchema(examKey)},
		},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(
			anthropic.NewDocumentBlock(anthropic.Base64PDFSourceParam{Data: base64.StdEncoding.EncodeToString(file.Data)}),
			anthropic.NewTextBlock(claudePrompt(examKey)),
		)},
	})
	message := anthropic.Message{}
	for stream.Next() {
		message.Accumulate(stream.Current())
	}
	if err := stream.Err(); err != nil {
		return claudeFileResult{}, fmt.Errorf("Claude Vision falhou em %s: %w", file.Metadata.Filename, err)
	}
	if message.StopReason != anthropic.StopReasonEndTurn {
		return claudeFileResult{}, fmt.Errorf("Claude Vision não concluiu %s (stop_reason=%s)", file.Metadata.Filename, message.StopReason)
	}
	var text strings.Builder
	for _, block := range message.Content {
		if b, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(b.Text)
		}
	}
	var result claudeFileResult
	if err := json.Unmarshal([]byte(text.String()), &result); err != nil {
		return claudeFileResult{}, fmt.Errorf("Claude Vision devolveu JSON inválido para %s", file.Metadata.Filename)
	}
	result.Usage = message.Usage
	return result, nil
}

// claudePatientIdentity resolves the identity locally, never via Claude: the
// operator's values when typed (validated by the handler), else the EyeSuite
// identity panel read by the local OCR parser from the ORIGINAL documents.
// ponytail: stops at the first sheet with a full identity (pre-fill speed); the
// operator confirms it, so no OD/OS cross-check here. The EyeSuite readings it
// made are returned (by SHA-256) so claudeLocalExamDates does not OCR them again.
func claudePatientIdentity(ctx context.Context, originals []UploadedFile, typed LocalIdentity) (map[string]any, string, map[string]*eyesuite.Identity, error) {
	if typed.FullName != "" {
		return map[string]any{"patient": map[string]any{"full_name": typed.FullName, "birth_date": typed.BirthDate}},
			"contexto local do operador (não enviado ao Claude)", nil, nil
	}
	identity := map[string]any{}
	readings := map[string]*eyesuite.Identity{}
	for _, file := range originals {
		if file.Metadata.ExamType != examtype.IOLCalculation {
			continue
		}
		read, err := eyesuite.ExtractIdentity(ctx, file.Data)
		if err != nil || read == nil {
			continue
		}
		readings[file.Metadata.SHA256] = read
		mergeLocalPatientIdentity(identity, identityReading(file.Metadata.Filename, read.FullName, read.BirthDateRaw, read.TimestampRaw, examSpecs[examtype.IOLCalculation].dateOrder))
		if localPatientIdentityComplete(identity) {
			break
		}
	}
	if !localPatientIdentityComplete(identity) {
		return nil, "", readings, errors.New("Claude Vision: nome e data de nascimento não foram lidos localmente do EyeSuite; informe-os manualmente")
	}
	return identity, "OCR local do EyeSuite original (não enviado ao Claude)", readings, nil
}

// claudeLocalExamDates: the anonymizer blacks out every date, so Claude never
// sees the exam dates (age, flow). They are read locally from the ORIGINAL
// Pentacam/EyeSuite files and replace Claude's (time-only) reading of that file.
// eyesuiteRead holds the EyeSuite identities claudePatientIdentity already read
// (by SHA-256); only the others are OCR'd here.
func claudeLocalExamDates(ctx context.Context, originals []UploadedFile, analysis map[string]any, eyesuiteRead map[string]*eyesuite.Identity) {
	type examDate struct{ raw, order string }
	reads, _ := parallelwork.Map(ctx, originals, len(originals), func(workContext context.Context, file UploadedFile) (examDate, error) {
		var read examDate
		var err error
		switch file.Metadata.ExamType {
		case examtype.Pentacam:
			var identity pentacam.Identity
			identity, err = pentacam.ExtractIdentity(workContext, file.Data)
			read = examDate{identity.ExamDateRaw, examSpecs[examtype.Pentacam].dateOrder}
		case examtype.IOLCalculation:
			identity := eyesuiteRead[file.Metadata.SHA256]
			if identity == nil {
				identity, err = eyesuite.ExtractIdentity(workContext, file.Data)
			}
			if identity != nil {
				read = examDate{identity.TimestampRaw, examSpecs[examtype.IOLCalculation].dateOrder}
			}
		}
		if err != nil {
			// The exam date then stays as Claude read it.
			log.Printf("intake: local exam date of %.8s not read: %v", file.Metadata.SHA256, err)
			return examDate{}, nil
		}
		return read, nil
	})
	entries, _ := analysis["verificacao_identidade"].([]any)
	for index, read := range reads {
		if strings.TrimSpace(read.raw) == "" {
			continue
		}
		for _, raw := range entries {
			if entry, _ := raw.(map[string]any); entry != nil && entry["source"] == originals[index].Metadata.Filename {
				entry["timestamp_lido"], entry["date_order"] = read.raw, read.order
				entry["method"], entry["confidence"] = "local_ocr_tesseract", "deterministic_template"
			}
		}
	}
}

// claudeLocalMeasurementDates reads each original EyeSuite's per-eye
// measurement date locally ("LS900 27/11/2026"), keyed by SHA-256 then eye.
// A failed read leaves the field missing (its diagnostic says so).
func claudeLocalMeasurementDates(ctx context.Context, originals []UploadedFile) map[string]map[string]string {
	result := map[string]map[string]string{}
	for _, file := range originals {
		if file.Metadata.ExamType != examtype.IOLCalculation {
			continue
		}
		read, err := eyesuite.ExtractPDF(ctx, file.Data)
		if err != nil {
			log.Printf("intake: local measurement date of %.8s not read: %v", file.Metadata.SHA256, err)
			continue
		}
		eyes, _ := read.Exam["eyes"].(map[string]any)
		for eyeName, raw := range eyes {
			payload, _ := raw.(map[string]any)
			if date, _ := payload["measurement_date"].(string); date != "" {
				if result[file.Metadata.SHA256] == nil {
					result[file.Metadata.SHA256] = map[string]string{}
				}
				result[file.Metadata.SHA256][eyeName] = date
			}
		}
	}
	return result
}

// loadClaudeFixture reads a recorded answer file: {"files": {"<sha256>":
// claudeFileResult}}, replayed instead of calling the API.
func loadClaudeFixture(path string) (map[string]claudeFileResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fixture struct {
		Files map[string]claudeFileResult `json:"files"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		return nil, fmt.Errorf("CLAUDE_VISION_FIXTURE inválido: %w", err)
	}
	return fixture.Files, nil
}

// extractPatientClaude: status is the engine status the handler checked.
// localDates: per original SHA-256, the measurement date of each eye read
// locally (claudeLocalMeasurementDates); Claude only sees them blacked out.
func extractPatientClaude(ctx context.Context, claude config.Claude, status ClaudeVisionStatus, files []UploadedFile, identity map[string]any, identitySource string, localDates map[string]map[string]string) (map[string]any, error) {
	examKeys := make([]string, len(files))
	for index, file := range files {
		if !file.Anonymized || file.Metadata.ContentType != "application/pdf" {
			return nil, fmt.Errorf("%s não passou pelo gate local de anonimização; o Claude Vision não aceita documentos originais", file.Metadata.Filename)
		}
		// Exactly the bytes the operator approved, or nothing is sent.
		if file.ApprovedSHA256 == "" || upload.SHA256Hex(file.Data) != file.ApprovedSHA256 {
			return nil, fmt.Errorf("%s não corresponde ao documento anonimizado aprovado; o Claude Vision não o envia", file.Metadata.Filename)
		}
		examKeys[index] = file.Metadata.ExamType
		if !claudeVisionSupports(examKeys[index]) {
			return nil, fmt.Errorf("%s: exame %q não é suportado pelo Claude Vision", file.Metadata.Filename, file.Metadata.ExamType)
		}
	}

	var fixture map[string]claudeFileResult
	if status.Mode == "fixture" {
		var err error
		if fixture, err = loadClaudeFixture(claude.Fixture); err != nil {
			return nil, err
		}
	}

	progress.Report(ctx, 5, "claude", fmt.Sprintf("Claude Vision (%s) — enviando %d documento(s) anonimizado(s)", status.Mode, len(files)))
	indexes := make([]int, len(files))
	for index := range files {
		indexes[index] = index
	}
	results, err := parallelwork.Map(ctx, indexes, len(files), func(workContext context.Context, index int) (claudeFileResult, error) {
		file := files[index]
		fileContext := progress.WithFilename(workContext, file.Metadata.Filename)
		progress.Report(fileContext, 10, "claude", "Claude Vision lendo "+file.Metadata.Filename)
		var result claudeFileResult
		var err error
		if fixture != nil {
			var recorded bool
			if result, recorded = fixture[file.Metadata.SHA256]; !recorded {
				err = fmt.Errorf("CLAUDE_VISION_FIXTURE não tem resposta para %s", file.Metadata.Filename)
			}
		} else {
			result, err = requestClaudeFile(fileContext, claude, file, examKeys[index])
		}
		if err == nil {
			progress.Report(fileContext, 100, "claude", "Claude Vision concluiu "+file.Metadata.Filename)
		}
		return result, err
	})
	if err != nil {
		return nil, err
	}

	progress.Report(ctx, 85, "validation", "Validando a resposta do Claude contra a especificação dos campos")
	analysis := map[string]any{}
	evidence := []any{}
	for index, file := range files {
		fileEvidence, err := mergeClaudeResult(analysis, file, examKeys[index], results[index], localDates[file.Metadata.SHA256])
		if err != nil {
			return nil, err
		}
		evidence = append(evidence, fileEvidence)
	}
	analysis["extraction_notes"] = map[string]any{
		"method":               "claude_vision",
		"engine":               "claude_vision",
		"model":                claude.Model,
		"mode":                 status.Mode,
		"scope":                "campos de field_spec.json com caminho no app; PDFs rasterizados pelo gate local de anonimização",
		"identity_source":      identitySource,
		"clinical_use_warning": "Extração demonstrativa: confira os valores antes de confirmar.",
		"claude_usage":         claudeUsageSummary(claude.Model, status.Mode, results),
	}
	analysis["claude_vision_evidence"] = evidence
	for key, value := range identity {
		analysis[key] = value
	}

	enrichSourceFiles(analysis, files)
	progress.Report(ctx, 100, "consolidation", "Extração Claude Vision concluída")
	return analysis, nil
}

// mergeClaudeResult validates one file's answer and writes it into analysis
// exactly like the OCR writers: values at the spec app path, diagnostics via
// extractionfields (invalid values removed, never coerced), TKC dash as the
// same not_applicable/recognition hint, an identity entry with an ISO
// timestamp. It returns the file's evidence.
func mergeClaudeResult(analysis map[string]any, file UploadedFile, examKey string, result claudeFileResult, localDates map[string]string) (map[string]any, error) {
	if result.ExamType != examKey {
		return nil, fmt.Errorf("%s: classificado como %s, mas o Claude identificou %s; revise a classificação", file.Metadata.Filename, examKey, result.ExamType)
	}
	var evidence map[string]any
	writeFile(analysis, file, func(hints fieldHints) error {
		evidence = writeClaudeResult(analysis, file, examKey, result, hints, localDates)
		return nil
	})
	return evidence, nil
}

func writeClaudeResult(analysis map[string]any, file UploadedFile, examKey string, result claudeFileResult, fieldHints fieldHints, localDates map[string]string) map[string]any {
	fields := map[string]extractionfields.Field{}
	for _, field := range extractionfields.Fields(examKey) {
		fields[field.Name] = field
	}
	allowedEyes := examtype.DocumentEyes(file.Metadata.Eye)
	order := examSpecs[examKey].dateOrder

	exam := ensureExam(analysis, examKey)
	eyes := ensureEyes(exam)
	addSource(exam, file.Metadata.Filename)

	rejected := []any{}
	hints := map[string][]extractionfields.Hint{}
	seen := map[string]bool{}
	for _, m := range result.Measurements {
		field, known := fields[m.Field]
		key := m.Eye + "|" + m.Field
		switch {
		case !known:
			rejected = append(rejected, map[string]any{"eye": m.Eye, "field": m.Field, "reason": "campo fora da especificação"})
			continue
		case !slices.Contains(allowedEyes, m.Eye):
			rejected = append(rejected, map[string]any{"eye": m.Eye, "field": m.Field, "reason": "olho diferente da classificação do arquivo"})
			continue
		case seen[key]:
			rejected = append(rejected, map[string]any{"eye": m.Eye, "field": m.Field, "reason": "campo repetido"})
			continue
		}
		seen[key] = true
		eye, _ := eyes[m.Eye].(map[string]any)
		if eye == nil {
			eye = map[string]any{}
			eyes[m.Eye] = eye
		}
		hint := extractionfields.Hint{Spec: m.Field, Page: m.Page, Strategy: "claude_vision"}
		status := m.Status
		if status == "read" && field.Kind == "str" && m.Text != nil && isPrintedDash(*m.Text) {
			status = "printed_dash"
		}
		switch status {
		case "printed_dash":
			// A printed dash is an observed "no value" (TKC: no classification), not a missing read.
			hint.Status, hint.Stage, hint.Strategy = "not_applicable", "recognition", "printed_dash"
		case "unreadable":
			hint.Status, hint.Stage = "unreadable", "recognition"
		case "read":
			if value, ok := claudeValue(field, m, order); ok {
				setPath(eye, field.Path, value)
			} else {
				hint.Status, hint.Stage = "unreadable", "mapping"
			}
		default:
			rejected = append(rejected, map[string]any{"eye": m.Eye, "field": m.Field, "reason": "status desconhecido"})
			continue
		}
		hints[m.Eye] = append(hints[m.Eye], hint)
	}
	// The measurement date is blacked out in what Claude saw: the local
	// reading of the original is the value (it replaces anything Claude sent).
	if dateField, ok := fields["measurement_date"]; ok {
		for eyeName, date := range localDates {
			if !slices.Contains(allowedEyes, eyeName) {
				continue
			}
			eye, _ := eyes[eyeName].(map[string]any)
			if eye == nil {
				eye = map[string]any{}
				eyes[eyeName] = eye
			}
			setPath(eye, dateField.Path, date)
			hints[eyeName] = append(slices.DeleteFunc(hints[eyeName], func(h extractionfields.Hint) bool { return h.Spec == "measurement_date" }),
				extractionfields.Hint{Spec: "measurement_date", Page: 1, Strategy: "local_ocr_tesseract"})
		}
	}
	for eyeName, eyeHints := range hints {
		fieldHints.add(examKey, eyeName, eyeHints)
	}

	printed := ""
	if result.PrintedExamDate != nil {
		printed = strings.TrimSpace(*result.PrintedExamDate)
	}
	entry := map[string]any{
		"source":             file.Metadata.Filename,
		"timestamp_impresso": printed,
		"date_order":         order,
		"confidence":         "claude_vision",
		"method":             "claude_vision",
	}
	if iso, ok := examdate.Parse(printed, order); ok {
		entry["timestamp_lido"] = iso
	} else if printed != "" {
		entry["timestamp_lido"] = printed // ambiguous: the evaluator leaves it unread
	}
	appendIdentity(analysis, entry)

	device := ""
	if result.Device != nil {
		device = *result.Device
	}
	measurements := make([]any, 0, len(result.Measurements))
	for _, m := range result.Measurements {
		item := map[string]any{"eye": m.Eye, "field": m.Field, "status": m.Status, "printed": m.Printed, "page": m.Page}
		if m.Unit != nil {
			item["unit"] = *m.Unit
		}
		measurements = append(measurements, item)
	}
	return map[string]any{
		"file": file.Metadata.Filename, "sha256": file.Metadata.SHA256, "exam_type": result.ExamType,
		"device": device, "printed_exam_date": printed, "date_order": order,
		"measurements": measurements, "rejected": rejected,
	}
}

func isPrintedDash(text string) bool {
	switch strings.TrimSpace(text) {
	case "-", "—", "–", "--":
		return true
	}
	return false
}

// claudeValue converts one read measurement to the app value of its spec kind.
// Numbers are kept as Claude printed them (sign and decimals); range, decimals
// and integer-ness are checked afterwards by extractionfields.
func claudeValue(field extractionfields.Field, m claudeMeasurement, order string) (any, bool) {
	switch field.Kind {
	case "num", "int":
		if m.Value != nil {
			return *m.Value, true
		}
		if m.Text != nil { // tolerate a number sent as text ("-1,00")
			if n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(*m.Text), ",", "."), 64); err == nil {
				return n, true
			}
		}
	case "str":
		if m.Text != nil && strings.TrimSpace(*m.Text) != "" {
			return strings.TrimSpace(*m.Text), true
		}
	case "date":
		raw := m.Printed
		if m.Text != nil && *m.Text != "" {
			raw = *m.Text
		}
		if iso, ok := examdate.Parse(raw, order); ok {
			return iso[:10], true
		}
	}
	return nil, false
}

func setPath(root map[string]any, path []string, value any) {
	current := root
	for _, key := range path[:len(path)-1] {
		next, _ := current[key].(map[string]any)
		if next == nil {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
	current[path[len(path)-1]] = value
}

// claudeVisionSupports: the exam has numeric spec fields Claude may extract
// (its spec has hints); the others stay with the OCR engine.
func claudeVisionSupports(examKey string) bool {
	return examSpecs[examKey].claudeHints != nil
}

var iolClaudeHints = map[string]string{
	"lens_status": "lens status (Phakic, Pseudophakic...)", "measurement_date": "measurement date of this eye", "al_mm": "AL", "cct_um": "CCT", "ad_mm": "AD (aqueous depth)",
	"acd_mm": "ACD", "lt_mm": "LT", "k1_d": "front cornea K1", "k2_d": "front cornea K2", "k1_radius_mm": "K1 radius mm", "k1_axis_deg": "K1 axis", "k2_radius_mm": "K2 radius mm", "k2_axis_deg": "K2 axis",
	"k_mean_d": "K (mean) D", "k_mean_radius_mm": "K (mean) radius mm", "astig_d": "-AST value with its sign", "astig_axis_deg": "-AST axis",
	"wtw_mm": "WTW", "target_refraction_d": "Target refraction",
}

// NIDEK: R = OD, L = OS.
var specularClaudeHints = map[string]string{
	"cell_density_cells_mm2": "CD (cells/mm2)", "num_cells": "NUM", "avg_area_um2": "AVG", "sd_um2": "SD", "cv_pct": "CV", "max_area_um2": "MAX",
	"min_area_um2": "MIN", "hex_pct": "HEX", "ct_um": "CT (corneal thickness)",
}

var refractometryClaudeHints = map[string]string{
	"refraction_type": "refraction type", "sphere_d": "sphere (S)", "cylinder_d": "cylinder (C)", "axis_deg": "axis (A)", "vertex_distance_mm": "VD", "pd_mm": "PD",
}

func pentacamClaudeHints() map[string]string {
	hints := map[string]string{
		"qi": "QI quality label (e.g. OK)", "k1_d": "front cornea K1", "k2_d": "front cornea K2", "km_d": "front cornea Km",
		"astig_ant_d": "front cornea Astig.", "axis_flat_deg": "front cornea Axis (flat)", "kmax_ant_d": "K Max (Front)",
		"pachy_thinnest_um": "Pachy Thinnest Location", "pachy_pupil_center_um": "Pachy Pupil Center", "pachy_vertex_um": "Pachy Apex / vertex (normal)",
		"acd_ext_mm": "ACD (External)", "acd_int_mm": "ACD (Internal) from Cataract Pre-OP", "pns": "PNS (Pentacam Nucleus Staging) from Cataract Pre-OP",
		"z40_6mm_um": "Cataract Pre-OP: total corneal Z40 at 6 mm zone", "bad_d": "Belin/Ambrósio D (final D)", "art_max_um": "Belin/Ambrósio ART max",
		"isv": "Topometric ISV", "iva": "Topometric IVA", "iha": "Topometric IHA", "ihd": "Topometric IHD", "ki": "Topometric KI", "cki": "Topometric CKI",
		"tkc": "Topometric TKC classification text; a printed dash is status printed_dash", "abcd_staging": "ABCD staging text (e.g. A0 B0 C0 D)",
		"coma_z31_5mm_um": "corneal Zernike Z 3,1 coma magnitude at 5 mm zone", "coma_z31_5mm_axis_deg": "axis of that 5 mm coma", "coma_z31_6mm_um": "corneal Zernike Z 3,1 coma magnitude at 6 mm zone",
	}
	// The 4 mm coma components (items 77/78): six signed cells of the Pentacam
	// "Aberrometry Cornea" page; the magnitude is composed by the evaluator, never
	// read, and the 5/6 mm Anéis Corneanos values are never a substitute.
	for _, column := range [][2]string{{"ant", "WFA Anterior"}, {"post", "WFA Posterior"}, {"cornea", "WFA Córnea (total cornea)"}} {
		for _, degrees := range []string{"0", "90"} {
			hints["coma"+degrees+"_4mm_wfa_"+column[0]+"_um"] = fmt.Sprintf("Aberrometry Cornea page whose maximum diameter (Diâmetro Máximo) is 4.00 mm: row Coma %s°, column %s, with its printed sign; omit when that page is absent or not at 4.00 mm, never use the 5/6 mm Anéis Corneanos coma", degrees, column[1])
		}
	}
	return hints
}
