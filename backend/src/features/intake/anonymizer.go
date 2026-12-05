package intake

// The Claude path anonymizes inside the backend before any external request.
// This deliberately errs on the side of blocking: an unreadable identifier is
// safer left in Garage than sent to a model.
import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/parallelwork"
	pdfutil "refratia/backend/src/shared/pdf"
	progress "refratia/backend/src/shared/progress"
	"refratia/backend/src/shared/upload"
)

type anonymizerWord struct {
	Text string
	Box  image.Rectangle
}

// anonymizerVersion is bumped whenever the redaction rules change: a token
// issued by an older anonymizer no longer authorizes an extraction.
const anonymizerVersion = 2

// anonymizationManifest binds an operator review to exactly what was reviewed:
// the anonymizer version, the patient identity redacted against, each
// original and each anonymized copy (by SHA-256). Any change fails closed.
type anonymizationManifest struct {
	Version     int                         `json:"version"`
	IdentitySHA string                      `json:"identity_sha256"`
	Files       []anonymizationManifestFile `json:"files"`
}

type anonymizationManifestFile struct {
	OriginalSHA   string `json:"original_sha256"`
	AnonymizedSHA string `json:"anonymized_sha256"`
	Key           string `json:"key"`
}

// anonymizerTargets is what must not leave the machine beyond identity labels
// and dates: the patient's name parts (plus every upload's filename words) and
// birth year.
type anonymizerTargets struct {
	tokens    map[string]bool
	birthYear string
}

var nameConnectors = map[string]bool{"DE": true, "DA": true, "DO": true, "DAS": true, "DOS": true, "DI": true, "DU": true}

// newAnonymizerTargets fails closed: without a name and a birth date there is
// nothing to verify the redaction against.
func newAnonymizerTargets(fullName, birthDate string, files []UploadedFile) (anonymizerTargets, error) {
	targets := anonymizerTargets{tokens: map[string]bool{}}
	for _, part := range strings.FieldsFunc(fullName, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if clean := normalizeAnon(part); len(clean) >= 3 && !nameConnectors[clean] {
			targets.tokens[clean] = true
		}
	}
	if len(targets.tokens) == 0 || len(birthDate) < 4 || !regexp.MustCompile(`^\d{4}$`).MatchString(birthDate[:4]) {
		return targets, fmt.Errorf("nome e data de nascimento do paciente são obrigatórios para anonimizar")
	}
	targets.birthYear = birthDate[:4]
	for _, file := range files {
		for token := range filenameTokens(file.Metadata.Filename) {
			targets.tokens[token] = true
		}
	}
	return targets, nil
}

// anonymizationIdentitySHA fingerprints the identity a review was made against.
func anonymizationIdentitySHA(fullName, birthDate string) string {
	parts := strings.Fields(strings.ToUpper(fullName))
	return upload.SHA256Hex([]byte(strings.Join(parts, " ") + "|" + strings.TrimSpace(birthDate)))
}

func anonymizationManifestKey(token string) string {
	return caselayout.AnonymizedKey(token, "manifest.json")
}

var anonymizerLabel = regexp.MustCompile(`(?i)^(nome|name|paciente|patient|surname|sobrenome|id|cpf|rg|prontuario|matricula|nasc|nascimento|dob|birth|telefone|phone)[:;]*$`)
var anonymizerStop = regexp.MustCompile(`(?i)^(olho|eye|data|date|exame|exam|sexo|sex|idade|age|hora|time|mode)[:;]*$`)
var anonymizerDate = regexp.MustCompile(`(\d{1,2})[/.-](\d{1,2})[/.-]\d{2,4}`)

// looksLikeDate: a DMY or MDY date (both parts <= 31, one <= 12). OCR can misread
// a printed time (18:44:22 -> 15-44-22); that is not a date and must not block.
func looksLikeDate(text string) bool {
	for _, match := range anonymizerDate.FindAllStringSubmatch(text, -1) {
		first, _ := strconv.Atoi(match[1])
		second, _ := strconv.Atoi(match[2])
		if first >= 1 && second >= 1 && first <= 31 && second <= 31 && (first <= 12 || second <= 12) {
			return true
		}
	}
	return false
}

var anonymizerCPF = regexp.MustCompile(`^\d{3}[. ]?\d{3}[. ]?\d{3}[- ]?\d{2}$`)

func anonymizeClaudeFiles(ctx context.Context, client *fileStorage.Repository, files []UploadedFile, runID string, targets anonymizerTargets) ([]UploadedFile, error) {
	result := make([]UploadedFile, len(files))
	for index, file := range files {
		fileCtx := progress.WithFilename(ctx, file.Metadata.Filename)
		fileCtx = progress.TrackFileProgress(progress.WithRange(fileCtx, index*100/len(files), (index+1)*100/len(files)))
		pdfData, err := anonymizeClaudeFile(fileCtx, file, targets)
		if err != nil {
			anonymizerFileResult(fileCtx, progress.FileFailed, err.Error())
			return nil, fmt.Errorf("anonimização bloqueada para %s: %w", file.Metadata.Filename, err)
		}
		anonymizerFileResult(fileCtx, progress.FileExtracted, "Anonimizado")
		key := caselayout.AnonymizedKey(runID, fmt.Sprintf("%d-%s.pdf", index+1, upload.SHA256Hex(pdfData)[:16]))
		if err := client.Put(ctx, key, pdfData, "application/pdf"); err != nil {
			return nil, fmt.Errorf("não foi possível guardar o documento anonimizado: %w", err)
		}
		// The copy keeps the original's filename and SHA-256 (the manifest and
		// the review join it to the upload); type and size are the PDF's.
		anonymized := file
		anonymized.Data, anonymized.Anonymized = pdfData, true
		anonymized.Metadata.ContentType, anonymized.Metadata.Size, anonymized.Metadata.Key = "application/pdf", int64(len(pdfData)), key
		result[index] = anonymized
	}
	return result, nil
}

func anonymizerFileResult(ctx context.Context, status, message string) {
	filename := progress.Filename(ctx)
	emitFileResult(ctx, fileResult{Filename: filename, Status: status, Message: message})
}

func saveAnonymizationManifest(ctx context.Context, client *fileStorage.Repository, token, identitySHA string, files []UploadedFile) error {
	manifest := anonymizationManifest{Version: anonymizerVersion, IdentitySHA: identitySHA, Files: make([]anonymizationManifestFile, len(files))}
	for index, file := range files {
		manifest.Files[index] = anonymizationManifestFile{OriginalSHA: file.Metadata.SHA256, AnonymizedSHA: upload.SHA256Hex(file.Data), Key: file.Metadata.Key}
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return client.Put(ctx, anonymizationManifestKey(token), body, "application/json")
}

// anonymizationApproval is the backend's record of the operator's explicit
// confirmation after reviewing the copies: when, and the exact manifest
// confirmed (anonymizer version, identity fingerprint, original and
// anonymized SHA-256). RefratIA has no per-person login, so the operator's
// identity is not recorded or authenticated. Only approveAnonymization
// writes it, after re-checking the stored copies.
type anonymizationApproval struct {
	OperatorConfirmed bool                  `json:"operator_confirmed"`
	ApprovedAt        time.Time             `json:"approved_at"`
	Manifest          anonymizationManifest `json:"manifest"`
}

func anonymizationApprovalKey(token string) string {
	return caselayout.AnonymizedKey(token, "approval.json")
}

// covers: the operator confirmed, the approval is fresh (no older than the draft
// TTL, the life of the reviewed copies) and is for exactly this manifest.
func (approval anonymizationApproval) covers(manifest anonymizationManifest, now time.Time) error {
	if !approval.OperatorConfirmed || approval.ApprovedAt.IsZero() {
		return fmt.Errorf("anonimização sem confirmação do operador")
	}
	if age := now.Sub(approval.ApprovedAt); age < 0 || age > caselayout.DraftTTL {
		return fmt.Errorf("a aprovação da anonimização expirou; anonimize e confira novamente")
	}
	if !reflect.DeepEqual(approval.Manifest, manifest) {
		return fmt.Errorf("a aprovação não corresponde aos documentos anonimizados atuais; anonimize e confira novamente")
	}
	return nil
}

func readAnonymizationManifest(ctx context.Context, client *fileStorage.Repository, token string) (anonymizationManifest, error) {
	var manifest anonymizationManifest
	if !caselayout.ValidAnonymizationToken(token) {
		return manifest, fmt.Errorf("token de anonimização inválido")
	}
	if err := client.ReadJSON(ctx, anonymizationManifestKey(token), 1<<20, &manifest); err != nil {
		return manifest, fmt.Errorf("anonimização não encontrada")
	}
	return manifest, nil
}

// anonymizedCopies downloads every reviewed copy and checks it byte for byte
// (SHA-256) against the manifest.
func anonymizedCopies(ctx context.Context, client *fileStorage.Repository, manifest anonymizationManifest) ([][]byte, error) {
	copies := make([][]byte, len(manifest.Files))
	for index, entry := range manifest.Files {
		data, err := client.ReadBytes(ctx, entry.Key, 4*upload.MaxFileSize)
		if err != nil {
			return nil, fmt.Errorf("documento anonimizado indisponível")
		}
		if entry.AnonymizedSHA == "" || upload.SHA256Hex(data) != entry.AnonymizedSHA {
			return nil, fmt.Errorf("o documento anonimizado mudou desde a conferência; anonimize e confira novamente")
		}
		copies[index] = data
	}
	return copies, nil
}

// approveAnonymization records the operator's explicit confirmation of the
// copies under token, re-checking their bytes first. Without confirmed it
// refuses. An existing approval is returned as it is (its time stays).
func approveAnonymization(ctx context.Context, client *fileStorage.Repository, token string, confirmed bool, now time.Time) (anonymizationApproval, error) {
	if !confirmed {
		return anonymizationApproval{}, fmt.Errorf("aprovação recusada: o operador não confirmou a conferência da anonimização")
	}
	manifest, err := readAnonymizationManifest(ctx, client, token)
	if err != nil {
		return anonymizationApproval{}, err
	}
	if manifest.Version != anonymizerVersion || manifest.IdentitySHA == "" || len(manifest.Files) == 0 {
		return anonymizationApproval{}, fmt.Errorf("a anonimização foi feita por uma versão anterior do anonimizador; anonimize e confira novamente")
	}
	if _, err := anonymizedCopies(ctx, client, manifest); err != nil {
		return anonymizationApproval{}, err
	}
	var existing anonymizationApproval
	switch err := client.ReadJSON(ctx, anonymizationApprovalKey(token), 1<<20, &existing); {
	case err == nil:
		return existing, existing.covers(manifest, now)
	case !fileStorage.IsNotFound(err):
		return anonymizationApproval{}, fmt.Errorf("não foi possível ler a aprovação da anonimização")
	}
	approval := anonymizationApproval{OperatorConfirmed: true, ApprovedAt: now.UTC(), Manifest: manifest}
	body, err := json.Marshal(approval)
	if err != nil {
		return anonymizationApproval{}, err
	}
	if err := client.Put(ctx, anonymizationApprovalKey(token), body, "application/json"); err != nil {
		return anonymizationApproval{}, fmt.Errorf("não foi possível registrar a aprovação da anonimização")
	}
	return approval, nil
}

// loadAnonymizedClaudeFiles returns the approved copies for originals: the
// manifest must match these originals, identity and anonymizer version; a
// valid approval must cover that manifest; each copy must still hash to what
// was approved. ApprovedSHA256 carries that hash to the Claude request.
func loadAnonymizedClaudeFiles(ctx context.Context, client *fileStorage.Repository, token, identitySHA string, originals []UploadedFile, now time.Time) ([]UploadedFile, anonymizationApproval, error) {
	var approval anonymizationApproval
	manifest, err := readAnonymizationManifest(ctx, client, token)
	if err != nil {
		return nil, approval, err
	}
	if err := manifest.authorizes(identitySHA, originals); err != nil {
		return nil, approval, err
	}
	if err := client.ReadJSON(ctx, anonymizationApprovalKey(token), 1<<20, &approval); err != nil {
		return nil, approval, fmt.Errorf("anonimização ainda não aprovada pelo operador; confira e aprove os documentos anonimizados")
	}
	if err := approval.covers(manifest, now); err != nil {
		return nil, approval, err
	}
	copies, err := anonymizedCopies(ctx, client, manifest)
	if err != nil {
		return nil, approval, err
	}
	result := make([]UploadedFile, len(originals))
	for index, original := range originals {
		result[index] = original
		result[index].Data, result[index].Anonymized = copies[index], true
		result[index].ApprovedSHA256 = manifest.Files[index].AnonymizedSHA
		result[index].Metadata.ContentType = "application/pdf"
	}
	return result, approval, nil
}

// authorizes: the review covered exactly these originals, this identity and
// this anonymizer version. Anything else fails closed.
func (manifest anonymizationManifest) authorizes(identitySHA string, originals []UploadedFile) error {
	if len(manifest.Files) != len(originals) {
		return fmt.Errorf("manifesto de anonimização inválido")
	}
	if manifest.Version != anonymizerVersion {
		return fmt.Errorf("a anonimização foi feita por uma versão anterior do anonimizador; anonimize e confira novamente")
	}
	if manifest.IdentitySHA == "" || manifest.IdentitySHA != identitySHA {
		return fmt.Errorf("a identidade do paciente mudou desde a conferência; anonimize e confira novamente")
	}
	for index, original := range originals {
		entry := manifest.Files[index]
		if entry.OriginalSHA != original.Metadata.SHA256 || entry.Key == "" || entry.AnonymizedSHA == "" {
			return fmt.Errorf("os arquivos enviados não correspondem à conferência de anonimização")
		}
	}
	return nil
}

// anonymizeClaudeFile returns file as a PDF with every identifier blacked out.
// The returned PDF itself is rendered and re-read before it is accepted.
func anonymizeClaudeFile(ctx context.Context, file UploadedFile, targets anonymizerTargets) ([]byte, error) {
	progress.Report(ctx, 1, "anonymization", "Renderizando páginas")
	pages, err := anonymizerPages(ctx, file.Data, file.Metadata.ContentType)
	if err != nil {
		return nil, err
	}
	indexes := make([]int, len(pages))
	for index := range pages {
		indexes[index] = index
	}
	// ponytail: 4 pages at a time; tesseract is CPU-bound.
	redacted, err := parallelwork.Map(ctx, indexes, 4, func(ctx context.Context, index int) ([]byte, error) {
		progress.Report(ctx, 5+index*95/len(pages), "anonymization", fmt.Sprintf("Anonimizando página %d de %d", index+1, len(pages)))
		return redactUntilClean(ctx, pages[index], index, targets)
	})
	if err != nil {
		return nil, err
	}
	pdfData, err := imagesToPDF(redacted)
	if err != nil {
		return nil, err
	}
	if err := verifyAnonymizedPDF(ctx, pdfData, len(redacted), targets); err != nil {
		return nil, err
	}
	return pdfData, nil
}

// renderedAsSent: page through imagesToPDF and back, at its own pixel size.
func renderedAsSent(ctx context.Context, page []byte) ([]byte, error) {
	pdfData, err := imagesToPDF([][]byte{page})
	if err != nil {
		return nil, err
	}
	return pdfutil.RenderPageAtDPI(ctx, pdfData, 1, 72)
}

// verifyAnonymizedPDF renders the PDF exactly as it will be sent (72 DPI: one
// PDF point per stored pixel) and fails if any page still reads an identifier.
func verifyAnonymizedPDF(ctx context.Context, pdfData []byte, pageCount int, targets anonymizerTargets) error {
	pages, err := pdfutil.RenderPagesAtDPI(ctx, pdfData, pageCount, 72)
	if err != nil {
		return fmt.Errorf("verificação do PDF anonimizado: %w", err)
	}
	for index, page := range pages {
		words, err := anonymizerOCR(ctx, page)
		if err != nil {
			return err
		}
		if len(leakBoxes(words, targets)) > 0 {
			return fmt.Errorf("identificador ainda visível no PDF anonimizado (página %d)", index+1)
		}
	}
	return nil
}

// redactUntilClean blacks out the page's identifiers, then re-reads it as sent
// until nothing identifying is left (3 rounds, then it blocks).
func redactUntilClean(ctx context.Context, page []byte, index int, targets anonymizerTargets) ([]byte, error) {
	words, err := anonymizerOCR(ctx, page)
	if err != nil {
		return nil, err
	}
	boxes := anonymizerBoxes(words, targets)
	if len(boxes) == 0 {
		return nil, fmt.Errorf("nenhum identificador foi localizado com segurança")
	}
	// Re-OCR the redacted page; whatever still reads as an identifier is
	// blacked out too (re-OCR sees words the first pass merged or missed).
	// ponytail: 3 rounds, then block.
	// Each round reads the page as it will be sent (JPEG inside the PDF,
	// rendered back): compression can make a covered edge legible again.
	current := page
	for round := 0; ; round++ {
		current, err = redactPage(current, boxes)
		if err != nil {
			return nil, err
		}
		sent, err := renderedAsSent(ctx, current)
		if err != nil {
			return nil, err
		}
		left, err := anonymizerOCR(ctx, sent)
		if err != nil {
			return nil, err
		}
		if boxes = leakBoxes(left, targets); len(boxes) == 0 {
			break
		}
		if round == 2 {
			return nil, fmt.Errorf("identificador ainda visível após a verificação (página %d)", index+1)
		}
	}
	return current, nil
}

func anonymizerPages(ctx context.Context, data []byte, contentType string) ([][]byte, error) {
	if strings.EqualFold(contentType, "application/pdf") || bytes.HasPrefix(data, []byte("%PDF")) {
		count, _, err := pdfutil.Inspect(ctx, data)
		if err != nil {
			return nil, err
		}
		return pdfutil.RenderPagesAtDPI(ctx, data, count, 300)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("imagem inválida: %w", err)
	}
	pngData, err := ocr.EncodePNG(img)
	return [][]byte{pngData}, err
}

// anonymizerOCR reads the page twice, sparse (PSM 11) and automatic layout
// (PSM 3): each segmentation reads words the other merges or misreads.
func anonymizerOCR(ctx context.Context, data []byte) ([]anonymizerWord, error) {
	words := make([]anonymizerWord, 0)
	for _, psm := range []int{11, 3} {
		tsv, err := ocr.Recognize(ctx, data, psm, "", true)
		if err != nil {
			return nil, err
		}
		words = append(words, tsvWords(tsv)...)
	}
	return words, nil
}

func tsvWords(tsv string) []anonymizerWord {
	words := make([]anonymizerWord, 0)
	for _, line := range strings.Split(tsv, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 12 || parts[0] != "5" || strings.TrimSpace(parts[11]) == "" {
			continue
		}
		var x, y, w, h int
		fmt.Sscanf(strings.Join(parts[6:10], " "), "%d %d %d %d", &x, &y, &w, &h)
		words = append(words, anonymizerWord{Text: strings.TrimSpace(parts[11]), Box: image.Rect(x, y, x+w, y+h)})
	}
	return words
}

// anonymizerTrim also strips the period: Pentacam prints the label "Nasc.:".
const anonymizerTrim = " ,;:.|[]()"

func anonymizerBoxes(words []anonymizerWord, targets anonymizerTargets) []image.Rectangle {
	boxes := make([]image.Rectangle, 0)
	for i, word := range words {
		text := strings.Trim(word.Text, anonymizerTrim)
		if anonymizerLabel.MatchString(text) {
			box := word.Box
			for j := i + 1; j < len(words); j++ {
				next := words[j]
				if next.Box.Min.Y > word.Box.Max.Y+word.Box.Dy()*2 {
					break
				}
				if next.Box.Min.X < box.Max.X {
					continue
				}
				if anonymizerStop.MatchString(next.Text) {
					break
				}
				if next.Box.Min.X-box.Max.X > word.Box.Dx()*12 {
					break
				}
				box = box.Union(next.Box)
			}
			// The label itself is redacted too, even without a value beside it:
			// the post-redaction check rejects any visible identity label.
			boxes = append(boxes, box)
		}
		if targets.identifies(text) {
			boxes = append(boxes, word.Box)
		}
	}
	return mergeBoxes(boxes)
}

// leakBoxes: words still readable as an identifier or identity label.
func leakBoxes(words []anonymizerWord, targets anonymizerTargets) []image.Rectangle {
	boxes := []image.Rectangle{}
	for _, word := range words {
		text := strings.Trim(word.Text, anonymizerTrim)
		if anonymizerLabel.MatchString(text) || targets.identifies(text) {
			boxes = append(boxes, word.Box)
		}
	}
	return boxes
}

var anonymizerNonDigit = regexp.MustCompile(`\D+`)

// identifies: a name part (also one OCR edit away, for parts of 5+ letters),
// any date, a CPF, or the birth year inside a date-like word (OCR misreads
// "12/11/1977" as "1241/1977", which is no longer a valid date).
func (targets anonymizerTargets) identifies(text string) bool {
	if looksLikeDate(text) || anonymizerCPF.MatchString(text) {
		return true
	}
	clean := normalizeAnon(text)
	if targets.tokens[clean] {
		return true
	}
	if len(clean) >= 5 {
		for token := range targets.tokens {
			if len(token) >= 5 && withinOneEdit(clean, token) {
				return true
			}
		}
	}
	digits := anonymizerNonDigit.ReplaceAllString(text, "")
	return targets.birthYear != "" && strings.Contains(digits, targets.birthYear) && (len(digits) > 4 || len(digits) < len(strings.TrimSpace(text)))
}

// withinOneEdit: a and b differ by at most one substitution, insertion or deletion.
func withinOneEdit(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	if len(ra) < len(rb) {
		ra, rb = rb, ra
	}
	if len(ra)-len(rb) > 1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < len(ra) && j < len(rb) {
		if ra[i] == rb[j] {
			i, j = i+1, j+1
			continue
		}
		if edits++; edits > 1 {
			return false
		}
		if len(ra) == len(rb) {
			j++
		}
		i++
	}
	return edits+(len(ra)-i) <= 1
}

func filenameTokens(name string) map[string]bool {
	result := map[string]bool{}
	for _, token := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) }) {
		clean := normalizeAnon(token)
		if len(clean) >= 4 && !anonymizerLabel.MatchString(clean) && clean != "PENTACAM" && clean != "BIOMETRIA" {
			result[clean] = true
		}
	}
	return result
}

var accentFold = strings.NewReplacer("Á", "A", "À", "A", "Â", "A", "Ã", "A", "Ä", "A", "É", "E", "È", "E", "Ê", "E", "Ë", "E",
	"Í", "I", "Ì", "I", "Î", "I", "Ï", "I", "Ó", "O", "Ò", "O", "Ô", "O", "Õ", "O", "Ö", "O", "Ú", "U", "Ù", "U", "Û", "U", "Ü", "U", "Ç", "C", "Ñ", "N")

// normalizeAnon: upper case, accents folded (OCR drops them), letters and digits only.
func normalizeAnon(value string) string {
	value = accentFold.Replace(strings.ToUpper(value))
	value = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, value)
	return value
}

func mergeBoxes(boxes []image.Rectangle) []image.Rectangle {
	sort.Slice(boxes, func(i, j int) bool { return boxes[i].Min.Y < boxes[j].Min.Y })
	result := []image.Rectangle{}
	for _, box := range boxes {
		if len(result) > 0 && result[len(result)-1].Overlaps(box) {
			result[len(result)-1] = result[len(result)-1].Union(box)
		} else {
			result = append(result, box)
		}
	}
	return result
}

func redactPage(data []byte, boxes []image.Rectangle) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, image.Point{}, draw.Src)
	for _, box := range boxes {
		draw.Draw(rgba, box.Intersect(rgba.Bounds()), image.NewUniform(image.Black), image.Point{}, draw.Src)
	}
	return ocr.EncodePNG(rgba)
}

func imagesToPDF(pages [][]byte) ([]byte, error) {
	type obj struct{ body []byte }
	objects := []obj{{body: []byte("<< /Type /Catalog /Pages 2 0 R >>")}, {}}
	pageIDs := make([]int, len(pages))
	imageIDs := make([]int, len(pages))
	bounds := make([]image.Rectangle, len(pages))
	for i, data := range pages {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		var jpegData bytes.Buffer
		if err := jpeg.Encode(&jpegData, img, &jpeg.Options{Quality: 95}); err != nil {
			return nil, err
		}
		bounds[i] = img.Bounds()
		imageIDs[i] = len(objects) + 1
		objects = append(objects, obj{body: append([]byte(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", bounds[i].Dx(), bounds[i].Dy(), jpegData.Len())), append(jpegData.Bytes(), []byte("\nendstream")...)...)})
		pageIDs[i] = len(objects) + 1
		objects = append(objects, obj{})
	}
	kids := make([]string, len(pageIDs))
	for i, id := range pageIDs {
		kids[i] = fmt.Sprintf("%d 0 R", id)
	}
	objects[1].body = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	for i, id := range pageIDs {
		width, height := bounds[i].Dx(), bounds[i].Dy()
		content := fmt.Sprintf("q\n%d 0 0 %d 0 0 cm\n/Im%d Do\nQ\n", width, height, i)
		contentID := len(objects) + 1
		objects = append(objects, obj{body: []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))})
		objects[id-1].body = []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im%d %d 0 R >> >> /Contents %d 0 R >>", width, height, i, imageIDs[i], contentID))
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, item := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(item.body)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes(), nil
}
