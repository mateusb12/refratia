package classification

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"strings"
	"time"

	"refratia/backend/src/features/examParsers/pentacam"
	specularmicroscopy "refratia/backend/src/features/examParsers/specularmicroscopy"
	"refratia/backend/src/shared/examtype"
	pdfutil "refratia/backend/src/shared/pdf"
)

type File struct {
	Filename    string
	SHA256      string
	ContentType string
	Size        int64
	Data        []byte
}

type FileInspection struct {
	Filename           string          `json:"filename"`
	SHA256             string          `json:"sha256"`
	ContentType        string          `json:"contentType"`
	Size               int64           `json:"size"`
	Pages              int             `json:"pages,omitempty"`
	Width              int             `json:"width,omitempty"`
	Height             int             `json:"height,omitempty"`
	RecognizedExamType string          `json:"recognizedExamType,omitempty"`
	RecognizedEye      string          `json:"recognizedEye,omitempty"`
	FilenameConflict   bool            `json:"filenameConflict,omitempty"`
	Candidates         []ExamCandidate `json:"candidates"`
}

type ExamCandidate struct {
	ExamType string `json:"examType"`
	Score    int    `json:"score"`
	Reason   string `json:"reason"`
}

type Classification struct {
	SHA256   string `json:"sha256"`
	ExamType string `json:"examType"`
	Eye      string `json:"eye"`
}

func InspectFile(
	ctx context.Context,
	file File,
) FileInspection {
	item := FileInspection{
		Filename:    file.Filename,
		SHA256:      file.SHA256,
		ContentType: file.ContentType,
		Size:        file.Size,
		Candidates:  []ExamCandidate{},
	}

	if examType, eye, ok :=
		examtype.FromFilename(file.Filename); ok {
		item.RecognizedExamType = examType
		item.RecognizedEye = eye
	}

	if file.ContentType == "application/pdf" {
		pages, _, err := pdfutil.Inspect(ctx, file.Data)

		if err == nil {
			item.Pages = pages
		}

		// O tipo vem do conteúdo impresso (título do aparelho), não da
		// contagem de páginas nem do nome do arquivo.
		examType, contentEye, contentErr := ClassifyContentEye(ctx, file.ContentType, file.Data)
		if contentErr != nil {
			log.Printf("classification: content of %.8s unreadable: %v", file.SHA256, contentErr)
		}
		if examType != "" {
			item.Candidates = append(
				item.Candidates,
				ExamCandidate{
					ExamType: examType,
					Score:    95,
					Reason:   "título do aparelho reconhecido no conteúdo do PDF",
				},
			)

			if item.RecognizedExamType != examType {
				// Conteúdo prevalece sobre o nome; o frontend vê a divergência.
				item.FilenameConflict = item.RecognizedExamType != ""
				item.RecognizedExamType = examType
				item.RecognizedEye = ""
			}
			// A Pentacam prints its eye; the filename's may be missing or
			// unreadable (a misspelt "PENTACAN OD" yields no eye at all).
			if examType == examtype.Pentacam {
				if contentEye, contentErr = pentacam.DetectEye(ctx, file.Data); contentErr != nil {
					log.Printf("classification: Pentacam eye of %.8s unreadable: %v", file.SHA256, contentErr)
				}
			}
			if contentEye != "" {
				item.RecognizedEye = contentEye
			}
		}

		return item
	}

	// Para imagens, dimensão continua sendo metadata útil para a UI,
	// mas NÃO é usada como evidência do tipo de exame.
	if config, _, err :=
		image.DecodeConfig(bytes.NewReader(file.Data)); err == nil {
		item.Width = config.Width
		item.Height = config.Height
	}

	// Para imagens, o tipo NÃO é inferido por resolução,
	// dimensão ou aspect ratio.
	//
	// Microscopia especular só vira candidata quando o
	// detector da própria feature encontra a mesma evidência
	// semântica exigida pelo extrator determinístico.
	if strings.HasPrefix(
		strings.ToLower(file.ContentType),
		"image/",
	) {
		detected, detectErr :=
			specularmicroscopy.Detect(
				ctx,
				file.Data,
			)

		// Falha de OCR no prefiltro não deve impedir upload.
		// Nesse caso o usuário simplesmente classifica manualmente.
		if detectErr == nil && detected {
			specular, _ := examtype.Lookup(examtype.Specular)
			item.RecognizedExamType = specular.Key
			item.RecognizedEye = specular.ForcedEye
			item.Candidates =
				append(
					item.Candidates,
					ExamCandidate{
						ExamType: specular.Key,
						Score:    90,
						Reason: "OCR reconheceu Cell Density " +
							"com valor plausível",
					},
				)
		}
	}

	if item.RecognizedExamType == "" &&
		strings.HasPrefix(strings.ToLower(file.ContentType), "image/") {
		if examType, _, _ := ClassifyContentEye(
			ctx,
			file.ContentType,
			file.Data,
		); examType != "" {
			item.RecognizedExamType = examType
			item.RecognizedEye = ""
			item.Candidates = append(
				item.Candidates,
				ExamCandidate{
					ExamType: examType,
					Score:    85,
					Reason:   "conteúdo da imagem reconhecido por OCR",
				},
			)
		}
	}

	return item
}

func ParseClassifications(
	values []string,
) (map[string]Classification, error) {
	result :=
		make(map[string]Classification)

	for _, raw := range values {
		if strings.TrimSpace(raw) == "" {
			continue
		}

		var classifications []Classification

		if err :=
			json.Unmarshal(
				[]byte(raw),
				&classifications,
			); err != nil {
			return nil,
				fmt.Errorf(
					"classifications JSON inválido: %w",
					err,
				)
		}

		for _, classification := range classifications {
			sha :=
				strings.TrimSpace(
					classification.SHA256,
				)

			if sha == "" {
				return nil,
					fmt.Errorf(
						"classification sem sha256",
					)
			}

			exam, ok :=
				examtype.Resolve(
					classification.ExamType,
				)

			if !ok {
				return nil,
					fmt.Errorf(
						"examType inválido: %q",
						classification.ExamType,
					)
			}

			eye, validEye := examtype.NormalizeEye(classification.Eye)
			if exam.ForcedEye != "" {
				eye = exam.ForcedEye
			} else if !validEye {
				return nil,
					fmt.Errorf(
						"eye inválido: %q",
						classification.Eye,
					)
			}

			result[sha] =
				Classification{
					SHA256:   sha,
					ExamType: exam.Key,
					Eye:      eye,
				}
		}
	}

	return result, nil
}

func CanonicalExamFilename(
	patient string,
	examType string,
	eye string,
	extension string,
	sha256 string,
) string {
	label := "EXAME"
	if exam, ok := examtype.Resolve(examType); ok {
		label = exam.FilenameLabel
	}

	patient =
		strings.ToUpper(
			strings.TrimSpace(patient),
		)

	patient =
		strings.Join(
			strings.Fields(patient),
			"_",
		)

	if patient == "" {
		patient = "PACIENTE"
	}

	eye =
		strings.ToUpper(
			strings.TrimSpace(eye),
		)

	if eye == "" {
		eye = "AO"
	}

	// O prefixo do SHA-256 mantém únicas duas fotos do mesmo exame+olho no
	// mesmo lote (antes sobrescreviam-se) sem quebrar o parse do nome canônico.
	if len(sha256) > 8 {
		sha256 = sha256[:8]
	}

	return fmt.Sprintf(
		"%s__%s__%s__%s__%s.%s",
		label,
		eye,
		patient,
		sha256,
		time.Now().UTC().
			Format("20060102_150405"),
		extension,
	)
}
