package intake

// The optional OpenAI fallback of the OCR engine: it asks for what the local
// extractors left missing (gaps) and repairs incomplete EyeSuite biometry. It
// never overwrites a local value. Disabled when no API key is configured.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"refratia/backend/src/features/fileIdentification/extractionfields"
	patientFeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/examtype"
	pdfutil "refratia/backend/src/shared/pdf"
	progress "refratia/backend/src/shared/progress"
)

// extractionPrompt asks for the whole analysis. The exam keys come from
// examtype and each exam's field contract from extractionfields, so the
// prompt names exactly what the pipeline stores.
var extractionPrompt = buildExtractionPrompt()

// openAIExamNotes are the per-exam rules the field spec cannot express.
var openAIExamNotes = map[string]string{
	examtype.Refractometry: "refração por olho. Preserve sinais. Se o laudo de refratometria claramente omitir cilindro/eixo, registre cylinder_d como 0 e axis_deg como null conforme a convenção clínica do protocolo; se houver dúvida de leitura, use null e não infira",
	examtype.Retinography:  "ID do paciente, lateralidade e data/hora impressos na imagem. Não infira achados clínicos a partir da fotografia; só inclua findings/observations se houver texto explícito de laudo no próprio arquivo",
	examtype.OCT:           "identificação, data/hora e achados/observações do OCT; é informativo e exclusivo do Fluxo C",
}

func buildExtractionPrompt() string {
	var keys []string
	var contract strings.Builder
	for _, exam := range examtype.All {
		if exam.Protocol != examtype.Official {
			continue
		}
		keys = append(keys, exam.Key)
		var parts []string
		if fields := extractionfields.Fields(exam.Key); len(fields) > 0 {
			names := make([]string, len(fields))
			for index, field := range fields {
				names[index] = fmt.Sprintf("%s (%s)", field.Label, field.Name)
			}
			parts = append(parts, strings.Join(names, ", "))
		}
		if note := openAIExamNotes[exam.Key]; note != "" {
			parts = append(parts, note)
		}
		fmt.Fprintf(&contract, "- %s: %s;\n", exam.Key, strings.Join(parts, ". "))
	}
	return `Extraia e consolide TODOS os dados alfanuméricos legíveis dos documentos oftalmológicos enviados em um único JSON. Não faça diagnóstico, não invente valores e use null quando um dado não estiver visível.

Organize o resultado como paciente_compilado.json:
- schema_version, generated_on (AAAA-MM-DD) e language (pt-BR);
- patient: full_name, birth_date normalizada e formatos conflitantes encontrados;
- facility: nome, descrição, endereço e telefone quando existirem;
- conventions: OD, OS, AO, significado de null e separador decimal normalizado;
- source_files: um item por arquivo com path igual ao nome recebido, exam, eye, páginas/dimensões e conteúdo por página quando identificável;
- exams: use exatamente as chaves ` + strings.Join(keys, ", ") + ` quando aplicáveis. Inclua SOMENTE exames realmente evidenciados pelos arquivos; não crie chaves para exames ausentes. Cada exame deve ter source com os nomes dos arquivos correspondentes. Preserve aparelho, software, data/hora, qualidade, alertas, fonte e TODOS os campos, índices, medições, eixos, tabelas e cálculos legíveis. Separe olhos em eyes.OD e eyes.OS (ou AO quando realmente conjunto). Use nomes de campos técnicos em snake_case e inclua unidades no nome quando isso remover ambiguidade; não substitua a hierarquia específica do equipamento por um modelo genérico;
- extraction_notes: method, scope, not_encoded e clinical_use_warning. Esta chave fica no nível raiz, irmã de "exams", nunca dentro de "exams";
- verificacao_identidade: uma entrada por documento, com nome/nascimento/timestamp lidos, confiança e método da comparação. Divergência de identidade deve ser explícita e nunca omitida.

Contrato mínimo de campos por exame (não invente valores; quando não estiver no arquivo, registre como ausente):
` + contract.String() + `Não inclua um exame no objeto "exams" apenas porque ele é esperado pelo protocolo: inclua somente exames evidenciados pelos arquivos enviados.

Confronte identidade, datas e lateralidade entre os arquivos. Preserve avisos do equipamento e divergências do documento. Não resuma tabelas nem omita linhas repetidas por modelo de lente. Retorne somente um objeto JSON.`
}

const iolRepairPrompt = `Analise somente as imagens do PDF de biometria/cálculo de LIO enviado. Examine todas as páginas, principalmente a página que contém os blocos OD e OS no topo. Extraia os valores impressos separadamente para cada olho. Não use valores do Pentacam nem faça cálculos.

Retorne somente este objeto JSON, usando null apenas quando o campo não estiver legível:
{"eyes":{"OD":{"axial_length_mm":null,"keratometry":{"k1_d":null,"k1_axis_deg":null,"k2_d":null,"k2_axis_deg":null,"mean_k_d":null,"astigmatism_d":null,"astigmatism_axis_deg":null},"anterior_chamber_depth_mm":null,"aqueous_depth_mm":null,"lens_thickness_mm":null,"white_to_white_mm":null,"target_refraction_d":null},"OS":{"axial_length_mm":null,"keratometry":{"k1_d":null,"k1_axis_deg":null,"k2_d":null,"k2_axis_deg":null,"mean_k_d":null,"astigmatism_d":null,"astigmatism_axis_deg":null},"anterior_chamber_depth_mm":null,"aqueous_depth_mm":null,"lens_thickness_mm":null,"white_to_white_mm":null,"target_refraction_d":null}}}

No documento EyeSuite, leia AL como comprimento axial, K1/K2/K como ceratometria, -AST como astigmatismo, ACD, LT, WTW e Target Refraction. Preserve sinais negativos, casas decimais e eixos. A refração alvo pode estar impressa uma vez para cada olho ou uma vez para o exame; nesse caso replique o mesmo valor nos dois olhos.`

type openAIResponse struct {
	Status string `json:"status"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		} `json:"content"`
	} `json:"output"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// preparedFile is one input of an OpenAI request: a PDF is replaced by either
// its text layer or one PNG per page. The original filename is kept so
// source_files keep pointing to the user's document.
type preparedFile struct {
	File      UploadedFile
	Page      int
	TextLayer string
}

// applyOpenAIFallback fills the gaps the local extractors left (patient
// identity, Pentacam/specular fields, unclaimed files) and repairs incomplete
// EyeSuite biometry. A failed fallback keeps the local results; it is an error
// only when there are none.
func applyOpenAIFallback(executionContext context.Context, openAI config.OpenAI, analysis map[string]any, files []UploadedFile) error {
	var prepared []preparedFile
	if gaps := collectLocalGaps(analysis, files); len(gaps) > 0 {
		progress.Report(executionContext, 85, "fallback", "Resolvendo lacunas restantes")
		fallbackError := errOpenAIKeyMissing // without a key, no PDF is prepared or rendered
		if openAI.APIKey != "" {
			prepared, fallbackError = resolveLocalGapsWithFallback(executionContext, openAI, analysis, files, gaps)
		}
		if fallbackError != nil {
			if !localAnalysisHasExamResults(analysis) {
				return fallbackError
			}
			reason := fallbackFailureReason(fallbackError)
			log.Printf("intake: optional fallback unavailable (%s); local results kept", reason)
			markOptionalFallbackUnavailable(analysis, gaps, reason)
			progress.Report(executionContext, 95, "fallback", "Fallback complementar indisponível; mantendo resultados locais")
		}
	}

	repairFiles := iolFilesNeedingRepair(analysis, files)
	if len(repairFiles) == 0 || openAI.APIKey == "" {
		return nil
	}
	progress.Report(executionContext, 96, "iol", "Validando biometria")
	if prepared == nil {
		var errorValue error
		if prepared, errorValue = prepareExtractionFiles(executionContext, files); errorValue != nil {
			return errorValue
		}
	}
	output, errorValue := requestOpenAI(executionContext, openAI, prepareRepairFiles(repairFiles, prepared), iolRepairPrompt, 5000)
	var repair map[string]any
	if errorValue == nil {
		errorValue = json.Unmarshal([]byte(output), &repair)
	}
	if errorValue != nil {
		log.Printf("intake: IOL repair skipped: %v", errorValue)
		return nil
	}
	mergeIOLRepair(analysis, repair)
	return nil
}

func localAnalysisHasExamResults(analysis map[string]any) bool {
	exams, _ := analysis["exams"].(map[string]any)
	return len(exams) > 0
}

var errOpenAIKeyMissing = errors.New("extração indisponível: OPENAI_API_KEY não configurada")

// fallbackFailureReason is a short reason for a failed optional fallback,
// without the error text (it may quote filenames or document content).
func fallbackFailureReason(errorValue error) string {
	switch {
	case errors.Is(errorValue, errOpenAIKeyMissing):
		return "OPENAI_API_KEY não configurada"
	case errors.Is(errorValue, context.Canceled), errors.Is(errorValue, context.DeadlineExceeded):
		return "cancelado ou tempo esgotado"
	default:
		return "falha no serviço de extração"
	}
}

func markOptionalFallbackUnavailable(analysis map[string]any, gaps []string, reason string) {
	notes, _ := analysis["extraction_notes"].(map[string]any)
	if notes == nil {
		notes = map[string]any{}
		analysis["extraction_notes"] = notes
	}
	notes["fallback_warning"] = "Fallback complementar indisponível (" + reason + "); resultados locais preservados."
	notes["fallback_gaps"] = append([]string(nil), gaps...)
}

func resolveLocalGapsWithFallback(executionContext context.Context, openAI config.OpenAI, analysis map[string]any, files []UploadedFile, gaps []string) ([]preparedFile, error) {
	prepared, errorValue := prepareExtractionFiles(executionContext, localFallbackFiles(analysis, files))
	if errorValue != nil {
		return nil, errorValue
	}
	progress.Report(executionContext, 90, "fallback", "Executando fallback dos dados ausentes")
	output, errorValue := requestOpenAI(executionContext, openAI, prepared, extractionPromptForLocalGaps(analysis, files, gaps), 40000)
	if errorValue != nil {
		return prepared, errorValue
	}
	fallback, errorValue := decodeFallbackAnalysis(output)
	if errorValue != nil {
		return prepared, errorValue
	}
	stripLocallyResolvedExams(fallback, localResolvedExamKeys(analysis, files))
	mergeFallbackAnalysis(analysis, fallback)
	progress.Report(executionContext, 95, "fallback", "Lacunas consolidadas")
	return prepared, nil
}

func requestOpenAI(executionContext context.Context, openAI config.OpenAI, files []preparedFile, prompt string, maxOutputTokens int) (string, error) {
	if openAI.APIKey == "" {
		return "", errOpenAIKeyMissing
	}

	content := make([]map[string]any, 0, len(files)*2+1)
	content = append(content, map[string]any{"type": "input_text", "text": prompt})
	for _, prepared := range files {
		file := prepared.File
		content = append(content, map[string]any{"type": "input_text", "text": preparedPromptLabel(prepared)})
		if prepared.TextLayer != "" {
			content = append(content, map[string]any{"type": "input_text", "text": "Camada textual extraída deste documento:\n" + prepared.TextLayer})
			continue
		}
		dataURL := "data:" + file.Metadata.ContentType + ";base64," + base64.StdEncoding.EncodeToString(file.Data)
		if strings.HasPrefix(file.Metadata.ContentType, "image/") {
			content = append(content, map[string]any{"type": "input_image", "image_url": dataURL, "detail": "high"})
		} else {
			input := map[string]any{"type": "input_file", "filename": file.Metadata.Filename, "file_data": dataURL}
			if file.Metadata.ContentType == "application/pdf" {
				input["detail"] = "high"
			}
			content = append(content, input)
		}
	}

	body, errorValue := json.Marshal(map[string]any{
		"model":             openAI.Model,
		"store":             false,
		"max_output_tokens": maxOutputTokens,
		"input":             []map[string]any{{"role": "user", "content": content}},
		"text":              map[string]any{"format": map[string]any{"type": "json_object"}},
	})
	if errorValue != nil {
		return "", fmt.Errorf("não foi possível preparar a extração: %w", errorValue)
	}

	request, errorValue := http.NewRequestWithContext(executionContext, http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(string(body)))
	if errorValue != nil {
		return "", fmt.Errorf("não foi possível preparar a extração: %w", errorValue)
	}
	request.Header.Set("Authorization", "Bearer "+openAI.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, errorValue := (&http.Client{Timeout: 5 * time.Minute}).Do(request)
	if errorValue != nil {
		return "", fmt.Errorf("falha ao processar os documentos: %w", errorValue)
	}
	defer response.Body.Close()

	var result openAIResponse
	if errorValue := json.NewDecoder(io.LimitReader(response.Body, 10<<20)).Decode(&result); errorValue != nil {
		return "", errors.New("resposta inválida do serviço de extração")
	}
	if response.StatusCode >= 300 {
		if result.Error != nil && result.Error.Message != "" {
			return "", fmt.Errorf("falha na extração: %s", result.Error.Message)
		}
		return "", fmt.Errorf("falha na extração (HTTP %d)", response.StatusCode)
	}
	if result.Status != "completed" {
		return "", errors.New("a extração não foi concluída")
	}

	var output string
	for _, item := range result.Output {
		for _, part := range item.Content {
			if part.Refusal != "" {
				return "", fmt.Errorf("extração recusada: %s", part.Refusal)
			}
			if part.Type == "output_text" {
				output += part.Text
			}
		}
	}
	return output, nil
}

func prepareExtractionFiles(executionContext context.Context, files []UploadedFile) ([]preparedFile, error) {
	prepared := make([]preparedFile, 0, len(files))
	for _, file := range files {
		if file.Metadata.ContentType != "application/pdf" {
			prepared = append(prepared, preparedFile{File: file})
			continue
		}
		pages, textLayer, errorValue := pdfutil.Inspect(executionContext, file.Data)
		if errorValue != nil {
			return nil, fmt.Errorf("não foi possível preparar %s: %w", file.Metadata.Filename, errorValue)
		}
		if strings.TrimSpace(textLayer) != "" {
			prepared = append(prepared, preparedFile{File: file, TextLayer: textLayer})
			continue
		}
		pageImages, errorValue := pdfutil.RenderPagesAtDPI(executionContext, file.Data, pages, 180)
		if errorValue != nil {
			return nil, fmt.Errorf("não foi possível renderizar %s: %w", file.Metadata.Filename, errorValue)
		}
		for index, image := range pageImages {
			metadata := file.Metadata
			metadata.ContentType = "image/png"
			metadata.Size = int64(len(image))
			prepared = append(prepared, preparedFile{File: UploadedFile{Metadata: metadata, Data: image}, Page: index + 1})
		}
	}
	return prepared, nil
}

func preparedPromptLabel(file preparedFile) string {
	if file.Page > 0 {
		return fmt.Sprintf("Arquivo: %s — página %d", file.File.Metadata.Filename, file.Page)
	}
	return "Arquivo: " + file.File.Metadata.Filename
}

func prepareRepairFiles(files []UploadedFile, prepared []preparedFile) []preparedFile {
	wanted := map[string]bool{}
	for _, file := range files {
		wanted[file.Metadata.Filename] = true
	}
	result := make([]preparedFile, 0)
	for _, file := range prepared {
		if wanted[file.File.Metadata.Filename] {
			result = append(result, file)
		}
	}
	return result
}

func iolFilesNeedingRepair(analysis map[string]any, files []UploadedFile) []UploadedFile {
	exams, _ := analysis["exams"].(map[string]any)
	exam, _ := exams[examtype.IOLCalculation].(map[string]any)
	if exam == nil || !iolNeedsRepair(exam) {
		return nil
	}
	wanted := map[string]bool{}
	if sources, ok := exam["source"].([]any); ok {
		for _, source := range sources {
			wanted[filepath.Base(fmt.Sprint(source))] = true
		}
	}
	result := make([]UploadedFile, 0, len(wanted))
	for _, file := range files {
		if wanted[file.Metadata.Filename] {
			result = append(result, file)
		}
	}
	return result
}

func mergeIOLRepair(analysis, repair map[string]any) {
	exams, _ := analysis["exams"].(map[string]any)
	target, _ := exams[examtype.IOLCalculation].(map[string]any)
	targetEyes, _ := target["eyes"].(map[string]any)
	repairEyes, _ := repair["eyes"].(map[string]any)
	if targetEyes == nil || repairEyes == nil {
		return
	}
	for _, eyeName := range []string{"OD", "OS"} {
		targetEye, _ := targetEyes[eyeName].(map[string]any)
		repairEye, _ := repairEyes[eyeName].(map[string]any)
		if targetEye != nil && repairEye != nil {
			mergeMissingValues(targetEye, repairEye)
		}
	}
}

// mergeMissingValues copies into target the non-null values it lacks.
func mergeMissingValues(target, repair map[string]any) {
	for key, value := range repair {
		if value == nil {
			continue
		}
		if repairObject, ok := value.(map[string]any); ok {
			targetObject, _ := target[key].(map[string]any)
			if targetObject == nil {
				targetObject = map[string]any{}
				target[key] = targetObject
			}
			mergeMissingValues(targetObject, repairObject)
			continue
		}
		if existing, ok := target[key]; !ok || existing == nil {
			target[key] = value
		}
	}
}

// decodeFallbackAnalysis accepts a partial answer: patient, exams and an
// exam's source may be absent (it is merged onto the local exam), but every
// exam present must be an official key with an object payload.
func decodeFallbackAnalysis(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("o fallback não retornou um JSON válido")
	}
	var analysis map[string]any
	if errorValue := json.Unmarshal([]byte(raw), &analysis); errorValue != nil {
		return nil, fmt.Errorf("o fallback não retornou um JSON válido: %w", errorValue)
	}
	if analysis == nil {
		return nil, errors.New("o fallback retornou um objeto JSON vazio")
	}

	normalizeExtractionMetadata(analysis)
	patientFeature.NormalizeIdentityFields(analysis)
	normalizeRetinographyCanonical(analysis)

	if rawExams, hasExams := analysis["exams"]; hasExams {
		if rawExams == nil {
			delete(analysis, "exams")
		} else {
			exams, ok := rawExams.(map[string]any)
			if !ok {
				return nil, errors.New("fallback retornou exams em formato inválido")
			}
			for key, rawExam := range exams {
				if !examtype.IsOfficial(key) {
					return nil, fmt.Errorf("fallback retornou tipo de exame não previsto: %s", key)
				}
				if rawExam == nil {
					delete(exams, key)
					continue
				}
				if _, ok := rawExam.(map[string]any); !ok {
					return nil, fmt.Errorf("fallback retornou exame inválido: %s", key)
				}
			}
			if len(exams) == 0 {
				delete(analysis, "exams")
			}
		}
	}
	if len(analysis) == 0 {
		return nil, errors.New("fallback não retornou nenhum dado utilizável")
	}
	return analysis, nil
}

// normalizeRetinographyCanonical: the exam type already fixes the mode, and
// the eyes.OD/OS key is the canonical eye (structural, not clinical
// inference); date aliases produced by OCR, fallback and models are unified.
func normalizeRetinographyCanonical(analysis map[string]any) {
	exams, _ := analysis["exams"].(map[string]any)
	exam, _ := exams[examtype.Retinography].(map[string]any)
	eyes, _ := exam["eyes"].(map[string]any)
	if eyes == nil {
		return
	}

	var firstPatientID string
	for _, eye := range []string{"OD", "OS"} {
		payload, _ := eyes[eye].(map[string]any)
		if payload == nil {
			continue
		}
		payload["eye"] = eye
		if mode, _ := payload["mode"].(string); strings.TrimSpace(mode) == "" {
			payload["mode"] = "Retina"
		}
		if examDateTime, _ := payload["exam_datetime"].(string); strings.TrimSpace(examDateTime) == "" {
			for _, alias := range []string{"date_time", "acquisition_datetime", "timestamp", "time", "performed_at", "datetime", "dateTime"} {
				if value, _ := payload[alias].(string); strings.TrimSpace(value) != "" {
					payload["exam_datetime"] = strings.TrimSpace(value)
					break
				}
			}
		}
		if patientID, _ := payload["patient_id"].(string); firstPatientID == "" && strings.TrimSpace(patientID) != "" {
			firstPatientID = strings.TrimSpace(patientID)
		}
	}
	if id, _ := exam["id"].(string); strings.TrimSpace(id) == "" && firstPatientID != "" {
		exam["id"] = firstPatientID
	}
	if mode, _ := exam["device_or_mode"].(string); strings.TrimSpace(mode) == "" {
		exam["device_or_mode"] = "Retina"
	}
}

// Models sometimes place the envelope metadata inside exams despite the
// prompt. Move it back before validating the official exam keys.
func normalizeExtractionMetadata(analysis map[string]any) {
	exams, ok := analysis["exams"].(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"extraction_notes", "verificacao_identidade"} {
		value, exists := exams[key]
		if !exists {
			continue
		}
		if _, alreadyAtRoot := analysis[key]; !alreadyAtRoot {
			analysis[key] = value
		}
		delete(exams, key)
	}
}

func mergeFallbackAnalysis(local, fallback map[string]any) {
	fallbackIdentity, isList := fallback["verificacao_identidade"].([]any)
	if isList {
		delete(fallback, "verificacao_identidade")
	}
	mergeMissingValues(local, fallback)
	if len(fallbackIdentity) > 0 {
		current, _ := local["verificacao_identidade"].([]any)
		local["verificacao_identidade"] = append(current, fallbackIdentity...)
	}
}

func stripLocallyResolvedExams(fallback map[string]any, resolved map[string]bool) {
	exams, _ := fallback["exams"].(map[string]any)
	for key := range resolved {
		delete(exams, key)
	}
}

func extractionPromptForLocalGaps(analysis map[string]any, files []UploadedFile, gaps []string) string {
	keys := make([]string, 0)
	for key := range localResolvedExamKeys(analysis, files) {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	resolvedText := "nenhum"
	if len(keys) > 0 {
		resolvedText = strings.Join(keys, ", ")
	}

	return extractionPrompt + fmt.Sprintf(`

MODO FALLBACK LOCAL-FIRST:

O backend determinístico já processou os arquivos antes desta chamada.

Exames completamente resolvidos localmente:
%s

Gaps exatos ainda conhecidos:
%s

REGRAS OBRIGATÓRIAS DO FALLBACK:
- preencha somente informações realmente ausentes;
- em exames parcialmente resolvidos, retorne somente os subcampos correspondentes aos gaps acima;
- não reinterprete, corrija ou substitua valores que já foram resolvidos localmente;
- para patient_identity/document_identity, extraia somente a identificação necessária;
- não invente valores para gaps ilegíveis;
- campos não solicitados podem ser omitidos ou permanecer null;
- preserve lateralidade OD/OS do documento.

Os valores locais são autoritativos e serão preservados pelo backend.`, resolvedText, strings.Join(gaps, ", "))
}

// collectLocalGaps lists what the local extraction left missing: identity,
// Pentacam and specular fields, files no exam claimed, files without an
// identity reading.
func collectLocalGaps(analysis map[string]any, files []UploadedFile) []string {
	gaps := []string{}
	seen := map[string]bool{}
	add := func(gap string) {
		if !seen[gap] {
			seen[gap] = true
			gaps = append(gaps, gap)
		}
	}
	if !localPatientIdentityComplete(analysis) {
		add("patient_identity")
	}
	for _, gap := range pentacamLocalGaps(analysis) {
		add(gap)
	}
	for _, gap := range specularMicroscopyLocalGaps(analysis, files) {
		add(gap)
	}
	claimed := localClaimedFiles(analysis)
	identitySources := localIdentitySources(analysis)
	for _, file := range files {
		if !claimed[file.Metadata.Filename] {
			add("unresolved_file")
			continue
		}
		if !identitySources[file.Metadata.Filename] {
			add("document_identity")
		}
	}
	return gaps
}

// localFallbackFiles are the files the fallback must see: incomplete
// specular files, and every file not both claimed by an exam and identified
// (unless the patient identity is already complete).
func localFallbackFiles(analysis map[string]any, files []UploadedFile) []UploadedFile {
	claimed := localClaimedFiles(analysis)
	identitySources := localIdentitySources(analysis)
	identityComplete := localPatientIdentityComplete(analysis)
	result := make([]UploadedFile, 0, len(files))
	for _, file := range files {
		if !specularMicroscopyFileNeedsFallback(analysis, file) && identityComplete && claimed[file.Metadata.Filename] && identitySources[file.Metadata.Filename] {
			continue
		}
		result = append(result, file)
	}
	return result
}

func localClaimedFiles(analysis map[string]any) map[string]bool {
	claimed := map[string]bool{}
	exams, _ := analysis["exams"].(map[string]any)
	for _, raw := range exams {
		exam, _ := raw.(map[string]any)
		sources, _ := exam["source"].([]any)
		for _, source := range sources {
			claimed[fmt.Sprint(source)] = true
		}
	}
	return claimed
}

func localIdentitySources(analysis map[string]any) map[string]bool {
	result := map[string]bool{}
	entries, _ := analysis["verificacao_identidade"].([]any)
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		if source, _ := entry["source"].(string); source != "" {
			result[source] = true
		}
	}
	return result
}
