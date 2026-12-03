package intake

// The Claude path anonymizes inside the backend before any external request.
// This deliberately errs on the side of blocking: an unreadable identifier is
// safer left in Garage than sent to a model.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/ocr"
	pdfutil "refratia/backend/src/shared/pdf"
	progress "refratia/backend/src/shared/progress"
)

type anonymizerWord struct {
	Text string
	Box  image.Rectangle
}

type anonymizationManifest struct {
	Files []anonymizationManifestFile `json:"files"`
}

type anonymizationManifestFile struct {
	OriginalSHA string `json:"original_sha256"`
	Key         string `json:"key"`
}

func anonymizationManifestKey(token string) string {
	return fmt.Sprintf("%sanonymized/%s/manifest.json", fileStorage.DraftsPrefix, token)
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

func anonymizeClaudeFiles(ctx context.Context, client fileStorage.Repository, files []UploadedFile, runID string) ([]UploadedFile, error) {
	result := make([]UploadedFile, len(files))
	for index, file := range files {
		fileCtx := progress.WithFilename(ctx, file.Metadata.Filename)
		fileCtx = progress.TrackFileProgress(progress.WithRange(fileCtx, index*100/len(files), (index+1)*100/len(files)))
		anonymized, err := anonymizeClaudeFile(fileCtx, file)
		if err != nil {
			anonymizerFileResult(fileCtx, "failed", err.Error())
			return nil, fmt.Errorf("anonimização bloqueada para %s: %w", file.Metadata.Filename, err)
		}
		anonymizerFileResult(fileCtx, "extracted", "Anonimizado")
		key := fmt.Sprintf("%sanonymized/%s/%d-%s.pdf", fileStorage.DraftsPrefix, runID, index+1, shortSHA(anonymized.Data))
		if _, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(storageBucket()), Key: aws.String(key), Body: bytes.NewReader(anonymized.Data),
			ContentType: aws.String("application/pdf"),
		}); err != nil {
			return nil, fmt.Errorf("não foi possível guardar o documento anonimizado: %w", err)
		}
		// The analysis remains joined to the original intake object. The bytes
		// sent to Claude are anonymous, but source_files must still validate
		// against the original upload persisted later in the draft.
		anonymized.Metadata.SHA256 = file.Metadata.SHA256
		anonymized.Metadata.Size = file.Metadata.Size
		anonymized.Metadata.ContentType = file.Metadata.ContentType
		anonymized.Metadata.OriginalFilename = file.Metadata.OriginalFilename
		anonymized.Metadata.Filename = file.Metadata.Filename
		anonymized.Metadata.Key = key
		result[index] = anonymized
	}
	return result, nil
}

func anonymizerFileResult(ctx context.Context, status, message string) {
	filename := progress.Filename(ctx)
	progress.Emit(ctx, progress.Event{Type: "file_result", Filename: filename, Payload: map[string]any{"filename": filename, "status": status, "message": message}})
}

func saveAnonymizationManifest(ctx context.Context, client fileStorage.Repository, token string, files []UploadedFile) error {
	manifest := anonymizationManifest{Files: make([]anonymizationManifestFile, len(files))}
	for index, file := range files {
		manifest.Files[index] = anonymizationManifestFile{OriginalSHA: file.Metadata.SHA256, Key: file.Metadata.Key}
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(storageBucket()), Key: aws.String(anonymizationManifestKey(token)),
		Body: bytes.NewReader(body), ContentType: aws.String("application/json"),
	})
	return err
}

func loadAnonymizedClaudeFiles(ctx context.Context, client fileStorage.Repository, token string, originals []UploadedFile) ([]UploadedFile, error) {
	if !strings.HasPrefix(token, "anon-") || len(token) != len("anon-")+8 {
		return nil, fmt.Errorf("token de anonimização inválido")
	}
	object, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(storageBucket()), Key: aws.String(anonymizationManifestKey(token))})
	if err != nil {
		return nil, fmt.Errorf("anonimização não encontrada")
	}
	defer object.Body.Close()
	raw, err := io.ReadAll(object.Body)
	if err != nil {
		return nil, err
	}
	var manifest anonymizationManifest
	if err := json.Unmarshal(raw, &manifest); err != nil || len(manifest.Files) != len(originals) {
		return nil, fmt.Errorf("manifesto de anonimização inválido")
	}
	result := make([]UploadedFile, len(originals))
	for index, original := range originals {
		entry := manifest.Files[index]
		if entry.OriginalSHA != original.Metadata.SHA256 || entry.Key == "" {
			return nil, fmt.Errorf("os arquivos enviados não correspondem à conferência de anonimização")
		}
		anonymous, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(storageBucket()), Key: aws.String(entry.Key)})
		if err != nil {
			return nil, fmt.Errorf("documento anonimizado indisponível")
		}
		data, readErr := io.ReadAll(anonymous.Body)
		anonymous.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		result[index] = original
		result[index].Data = data
		result[index].Anonymized = true
		result[index].Metadata.ContentType = "application/pdf"
	}
	return result, nil
}

func storageBucket() string {
	if value := strings.TrimSpace(os.Getenv("BUCKET_NAME")); value != "" {
		return value
	}
	return "refratia"
}

func anonymizeClaudeFile(ctx context.Context, file UploadedFile) (UploadedFile, error) {
	progress.Report(ctx, 1, "anonymization", "Renderizando páginas")
	pages, err := anonymizerPages(ctx, file.Data, file.Metadata.ContentType)
	if err != nil {
		return UploadedFile{}, err
	}
	tokens := filenameTokens(file.Metadata.Filename)
	redacted := make([][]byte, len(pages))
	for index, page := range pages {
		progress.Report(ctx, 5+index*95/len(pages), "anonymization", fmt.Sprintf("Anonimizando página %d de %d", index+1, len(pages)))
		words, err := anonymizerOCR(ctx, page)
		if err != nil {
			return UploadedFile{}, err
		}
		boxes := anonymizerBoxes(words, tokens)
		if len(boxes) == 0 {
			return UploadedFile{}, fmt.Errorf("nenhum identificador foi localizado com segurança")
		}
		// Re-OCR the redacted page; whatever still reads as an identifier is
		// blacked out too (re-OCR sees words the first pass merged or missed).
		// ponytail: 3 rounds, then block.
		current := page
		for round := 0; ; round++ {
			current, err = redactPage(current, boxes)
			if err != nil {
				return UploadedFile{}, err
			}
			left, err := anonymizerOCR(ctx, current)
			if err != nil {
				return UploadedFile{}, err
			}
			if boxes = leakBoxes(left, tokens); len(boxes) == 0 {
				break
			}
			if round == 2 {
				return UploadedFile{}, fmt.Errorf("identificador ainda visível após a verificação (página %d)", index+1)
			}
		}
		redacted[index] = current
	}
	pdfData, err := imagesToPDF(redacted)
	if err != nil {
		return UploadedFile{}, err
	}
	digest := sha256.Sum256(pdfData)
	file.Data = pdfData
	file.Metadata.SHA256 = hex.EncodeToString(digest[:])
	file.Metadata.Size = int64(len(pdfData))
	file.Metadata.ContentType = "application/pdf"
	file.Metadata.CanonicalFilename = ""
	file.Metadata.Key = ""
	file.Anonymized = true
	return file, nil
}

func anonymizerPages(ctx context.Context, data []byte, contentType string) ([][]byte, error) {
	if strings.EqualFold(contentType, "application/pdf") || bytes.HasPrefix(data, []byte("%PDF")) {
		count, _, err := pdfutil.Inspect(ctx, data)
		if err != nil {
			return nil, err
		}
		return pdfutil.RenderAllPagesAtDPI(ctx, data, count, 300)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("imagem inválida: %w", err)
	}
	pngData, err := ocr.EncodePNG(img)
	return [][]byte{pngData}, err
}

func anonymizerOCR(ctx context.Context, data []byte) ([]anonymizerWord, error) {
	tsv, err := ocr.Recognize(ctx, data, 11, "", true)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(tsv, "\n")
	words := make([]anonymizerWord, 0)
	for _, line := range lines {
		parts := strings.Split(line, "\t")
		if len(parts) < 12 || parts[0] != "5" || strings.TrimSpace(parts[11]) == "" {
			continue
		}
		var x, y, w, h int
		fmt.Sscanf(strings.Join(parts[6:10], " "), "%d %d %d %d", &x, &y, &w, &h)
		words = append(words, anonymizerWord{Text: strings.TrimSpace(parts[11]), Box: image.Rect(x, y, x+w, y+h)})
	}
	return words, nil
}

func anonymizerBoxes(words []anonymizerWord, tokens map[string]bool) []image.Rectangle {
	boxes := make([]image.Rectangle, 0)
	for i, word := range words {
		text := strings.Trim(word.Text, " ,;:|[]()")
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
		clean := normalizeAnon(text)
		if tokens[clean] || looksLikeDate(text) || anonymizerCPF.MatchString(text) {
			boxes = append(boxes, word.Box)
		}
	}
	return mergeBoxes(boxes)
}

// leakBoxes: words still readable as an identifier or identity label.
func leakBoxes(words []anonymizerWord, tokens map[string]bool) []image.Rectangle {
	boxes := []image.Rectangle{}
	for _, word := range words {
		text := strings.Trim(word.Text, " ,;:|[]()")
		if anonymizerLabel.MatchString(text) || tokens[normalizeAnon(text)] || looksLikeDate(text) || anonymizerCPF.MatchString(text) {
			boxes = append(boxes, word.Box)
		}
	}
	return boxes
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

func normalizeAnon(value string) string {
	value = strings.ToUpper(value)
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
	for i, data := range pages {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		var jpegData bytes.Buffer
		if err := jpeg.Encode(&jpegData, img, &jpeg.Options{Quality: 95}); err != nil {
			return nil, err
		}
		imageIDs[i] = len(objects) + 1
		objects = append(objects, obj{body: append([]byte(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", img.Bounds().Dx(), img.Bounds().Dy(), jpegData.Len())), append(jpegData.Bytes(), []byte("\nendstream")...)...)})
		pageIDs[i] = len(objects) + 1
		objects = append(objects, obj{})
	}
	kids := make([]string, len(pageIDs))
	for i, id := range pageIDs {
		kids[i] = fmt.Sprintf("%d 0 R", id)
	}
	objects[1].body = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	for i, id := range pageIDs {
		img, _, _ := image.Decode(bytes.NewReader(pages[i]))
		content := fmt.Sprintf("q\n%d 0 0 %d 0 0 cm\n/Im%d Do\nQ\n", img.Bounds().Dx(), img.Bounds().Dy(), i)
		contentID := len(objects) + 1
		objects = append(objects, obj{body: []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))})
		objects[id-1].body = []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im%d %d 0 R >> >> /Contents %d 0 R >>", img.Bounds().Dx(), img.Bounds().Dy(), i, imageIDs[i], contentID))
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

func shortSHA(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])[:16]
}
