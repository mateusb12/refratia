package pentacam

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/profiling"
	"regexp"
	"strconv"
	"strings"
)

// pentacamCellSpec is a fixed-box fallback for one value: a tight crop read
// raw and binarized, each image under every PSM, the readings voted on.
type pentacamCellSpec struct {
	Key       string
	Page      int
	OCRRegion pentacamOCRRegion
	// PSMs read the cell; nil means 7, 8 and 13.
	PSMs []int
	// Override replaces a value the region text already read.
	Override bool
	// SingleVote accepts one unambiguous reading. These crops are isolated
	// and field-specific; on some Leptonica versions the printed value
	// survives only one threshold/PSM combination.
	SingleVote bool
}

func fillPentacamFocusedCells(
	ctx context.Context,
	pages map[int][]byte,
	values map[string]any,
	layout pentacamPageLayout,
	anchored map[string]anchoredValue,
	regionFailure func(page int, err error, keys ...string) error,
) error {
	specs := []pentacamCellSpec{
		{Key: "k1_d", Page: 4, OCRRegion: pentacamOCRRegion{535, 1270, 180, 70}, Override: true},
		// The Anéis Corneanos page repeats the labeled K1 value at a stable
		// location. It prevents the anterior-cornea map from selecting the
		// nearby 43.3 map annotation as K1.
		{Key: "k1_d", Page: layout.z31, OCRRegion: pentacamOCRRegion{500, 1800, 300, 140}, Override: true},
		{Key: "k2_d", Page: 4, OCRRegion: pentacamOCRRegion{535, 1335, 180, 70}},
		{Key: "km_d", Page: 4, OCRRegion: pentacamOCRRegion{535, 1385, 155, 85}},
		{Key: "astigmatism_d", Page: 4, OCRRegion: pentacamOCRRegion{535, 1455, 180, 70}},
		{Key: "thinnest_um", Page: layout.pachymetry, OCRRegion: pentacamOCRRegion{1840, 1540, 200, 60}, Override: true, SingleVote: true},

		// Página 9 — Topométrico / Estadiamento KC.
		// Célula K Máx. (ant.), sem incluir as bordas horizontais.
		{Key: "kmax_d", Page: layout.topometric, OCRRegion: pentacamOCRRegion{335, 2250, 155, 55}, PSMs: []int{7}},

		// Índices: use células um pouco mais largas para tolerar o OCR do
		// container sem misturar os valores vizinhos. They are read with
		// sparse-text PSMs.
		{Key: "isv", Page: layout.topometric, OCRRegion: pentacamOCRRegion{790, 2200, 170, 100}},
		{Key: "iha", Page: layout.topometric, OCRRegion: pentacamOCRRegion{1000, 2200, 140, 100}, PSMs: []int{11}, Override: true, SingleVote: true},
		{Key: "iva", Page: layout.topometric, OCRRegion: pentacamOCRRegion{842, 2293, 52, 31}},
		{Key: "ihd", Page: layout.topometric, OCRRegion: pentacamOCRRegion{1000, 2260, 160, 90}, PSMs: []int{11}},
		{Key: "ki", Page: layout.topometric, OCRRegion: pentacamOCRRegion{820, 2310, 180, 90}, PSMs: []int{6, 11}},

		{Key: "z40_6mm_um", Page: layout.z40, OCRRegion: pentacamOCRRegion{2298, 2095, 62, 45}, Override: true, SingleVote: true},
		{Key: "acd_internal_mm", Page: layout.acd, OCRRegion: pentacamOCRRegion{2250, 2400, 250, 150}},

		{Key: "art_max", Page: layout.badd, OCRRegion: pentacamOCRRegion{1648, 1490, 42, 31}},
		{Key: "z31_5mm_um", Page: layout.z31, OCRRegion: pentacamOCRRegion{1000, 1545, 180, 90}, Override: true},
	}

	for _, spec := range specs {
		if _, byAnchor := anchored[spec.Key]; byAnchor {
			continue // read by its label; the fixed box is only a fallback
		}
		current, present := values[spec.Key]
		if present && current == nil {
			continue // conflicting readings: stay empty
		}
		if present && !spec.Override {
			continue
		}

		page := pages[spec.Page]
		if len(page) == 0 {
			continue
		}

		value, ok, err := pentacamReadNumericCell(ctx, page, spec)
		if err := regionFailure(spec.Page, err, spec.Key); err != nil {
			return err
		}
		if ok {
			values[spec.Key] = value
		}
	}
	return nil
}

// pentacamReadNumericCell votes over the raw crop and four binarized 3x
// upscales (the decimal point is tiny; digits are never reconstructed). It
// returns an error only when no OCR call succeeded.
func pentacamReadNumericCell(
	ctx context.Context,
	page []byte,
	spec pentacamCellSpec,
) (float64, bool, error) {
	img, rect, err := pentacamRegion(ctx, page, spec.OCRRegion)
	if err != nil {
		return 0, false, err
	}
	raw, err := encodeRegionPNG(img, rect)
	if err != nil {
		return 0, false, err
	}

	psms := spec.PSMs
	if psms == nil {
		psms = []int{7, 8, 13}
	}

	votes := map[string]int{}
	values := map[string]float64{}
	readings := 0
	var failure error
	vote := func(text string) {
		readings++
		value, ok := pentacamNormalizeCell(strings.TrimSpace(text), spec.Key)
		if !ok {
			return
		}
		key := fmt.Sprintf("%.6f", value)
		votes[key]++
		values[key] = value
	}

	for _, psm := range psms {
		text, err := pentacamNumericOCR(ctx, raw, psm)
		if err != nil {
			failure = err
			continue
		}
		vote(text)
	}

	var variants []ocr.Variant
	for _, threshold := range []uint8{130, 160, 190, 220} {
		for _, psm := range psms {
			variants = append(variants, ocr.Variant{Scale: 3, Threshold: threshold, PSM: psm, Whitelist: pentacamNumericWhitelist})
		}
	}
	ocr.ReadVariants(ctx, img, rect, variants, func(_ ocr.Variant, text string) bool {
		vote(text)
		return true
	})

	if readings == 0 {
		if failure == nil {
			failure = ctx.Err()
		}
		return 0, false, fmt.Errorf("pentacam cell %s: no OCR reading: %w", spec.Key, failure)
	}

	bestKey := ""
	bestVotes := 0
	tie := false

	for key, count := range votes {
		if count > bestVotes {
			bestKey = key
			bestVotes = count
			tie = false
		} else if count == bestVotes {
			tie = true
		}
	}

	allowSingleVote := spec.SingleVote && len(values) == 1
	if (bestVotes < 2 && !allowSingleVote) || tie {
		return 0, false, nil
	}

	return values[bestKey], true, nil
}

const pentacamNumericWhitelist = "0123456789.,+-"

func pentacamNumericOCR(
	executionContext context.Context,
	data []byte,
	psm int,
) (string, error) {
	text, recognizeError := ocr.Recognize(executionContext, data, psm, pentacamNumericWhitelist, false)
	if recognizeError != nil {
		return "", recognizeError
	}
	return strings.TrimSpace(text), nil
}

func pentacamParseCellNumber(
	text string,
	requireDecimal bool,
	minValue,
	maxValue float64,
) (float64, bool) {
	text = strings.ReplaceAll(text, ",", ".")

	pattern := `[+-]?\d+(?:\.\d+)?`
	if requireDecimal {
		pattern = `[+-]?\d+\.\d+`
	}

	match := regexp.MustCompile(pattern).FindString(text)
	if match == "" {
		return 0, false
	}

	value, err := strconv.ParseFloat(match, 64)
	if err != nil || value < minValue || value > maxValue {
		return 0, false
	}

	return value, true
}

// cellVariants reads a cell at each scale, grey (auto-contrast) and binarized
// at 150, in every mode.
func cellVariants(scales []int, modes []ocr.Variant) []ocr.Variant {
	var variants []ocr.Variant
	for _, scale := range scales {
		for _, threshold := range []uint8{0, 150} {
			for _, mode := range modes {
				mode.Scale, mode.Threshold = scale, threshold
				variants = append(variants, mode)
			}
		}
	}
	return variants
}

// pentacamBinaryUpscale upscales a cell and binarizes it. Grey is the darkest
// colour channel, so red/blue (out-of-norm) text keeps its contrast, and a
// cell whose background is darker than its text (white digits on a red box)
// is inverted so the digits are always dark on light.
func pentacamBinaryUpscale(
	data []byte,
	scale int,
	threshold uint8,
) ([]byte, error) {
	defer profiling.Start(context.Background(), "preprocess.pentacam_binary_upscale").End(nil) // ctx-less: the summary attributes it by time
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	gray := ocr.PrepareGray(src, src.Bounds(), scale, 0)
	ocr.ThresholdDarkText(gray, threshold)

	var buf bytes.Buffer
	if err := png.Encode(&buf, gray); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// valueKeySpec maps the extractor's value keys to their field_spec.json
// field, so that every cell is normalised with its printed format.
var valueKeySpec = map[string]string{
	"k1_d": "k1_d", "k2_d": "k2_d", "km_d": "km_d", "astigmatism_d": "astig_ant_d",
	"kmax_d": "kmax_ant_d", "thinnest_um": "pachy_thinnest_um", "isv": "isv", "iva": "iva",
	"iha": "iha", "ihd": "ihd", "ki": "ki", "cki": "cki", "z40_6mm_um": "z40_6mm_um",
	"acd_internal_mm": "acd_int_mm", "art_max": "art_max_um", "z31_5mm_um": "coma_z31_5mm_um",
	"bad_d": "bad_d",
}

func pentacamNormalizeCell(text, key string) (float64, bool) {
	rule, ok := extractionfields.RuleFor(examKey, valueKeySpec[key])
	if !ok {
		return 0, false
	}
	return normalizePrinted(text, rule)
}
