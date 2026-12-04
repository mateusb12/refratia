package pentacam

import (
	"context"
	"image"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/parallelwork"
	pdfutil "refratia/backend/src/shared/pdf"

	progress "refratia/backend/src/shared/progress"
)

type pentacamDocumentField struct {
	Key     string
	Label   string
	Decimal bool
}

// pentacamPageLayout holds, per field group, the page of the screen that
// carries it. 0 means the report has no such screen: the fields stay missing
// ("not_applicable") and no other page is read in its place.
type pentacamPageLayout struct {
	anteriorCornea int
	pachymetry     int
	topometric     int
	badd           int
	z40            int
	acd            int
	z31            int
}

func pentacamFieldKeys(fields []pentacamDocumentField) []string {
	keys := make([]string, len(fields))
	for i, field := range fields {
		keys[i] = field.Key
	}
	return keys
}

// pentacamPageLayoutFromScreens derives the layout from the detected screens
// instead of the page count (9, 11 and 12 page reports all exist).
func pentacamPageLayoutFromScreens(screens map[Screen]int) pentacamPageLayout {
	return pentacamPageLayout{
		anteriorCornea: screens[ScreenRefractive],
		pachymetry:     screens[ScreenPachymetry],
		topometric:     screens[ScreenTopometric],
		badd:           screens[ScreenBelin],
		z40:            screens[ScreenCataract],
		acd:            screens[ScreenCataract],
		z31:            screens[ScreenRings],
	}
}

func ExtractPDF(executionContext context.Context, data []byte) (map[string]any, error) {
	exam, _, err := ExtractPDFWithHints(executionContext, data)
	return exam, err
}

// ExtractPDFWithHints is ExtractPDF plus the per-field extractor hints that
// feed the C4 diagnostics (strategy, screen, page, bbox, not_applicable).
func ExtractPDFWithHints(executionContext context.Context, data []byte) (map[string]any, []FieldHint, error) {
	pages := map[int][]byte{}

	progress.Report(
		executionContext,
		0,
		"pentacam",
		"Preparando páginas do Pentacam",
	)

	pageCount, _, errorValue := pdfutil.Inspect(executionContext, data)
	if errorValue != nil {
		return nil, nil, errorValue
	}

	screens, errorValue := DetectScreens(executionContext, data, pageCount)
	if errorValue != nil {
		return nil, nil, errorValue
	}
	layout := pentacamPageLayoutFromScreens(screens)
	renderPages := []int{}
	seenPage := map[int]bool{}
	for _, page := range []int{
		layout.anteriorCornea,
		layout.pachymetry,
		layout.topometric,
		layout.badd,
		layout.z40,
		layout.acd,
		layout.z31,
	} {
		if page > 0 && page <= pageCount && !seenPage[page] {
			seenPage[page] = true
			renderPages = append(renderPages, page)
		}
	}

	rendered, errorValue := parallelwork.Map(executionContext, renderPages, 3, func(executionContext context.Context, page int) ([]byte, error) {
		taskIdentifier, taskLabel := pentacamRenderTask(page)
		progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusRunning, 0)
		renderedPage, errorValue := pdfutil.RenderPageAtDPI(executionContext, data, page, 450)
		if errorValue != nil {
			progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusFailed, 100)
			return nil, errorValue
		}
		progress.ReportTask(executionContext, taskIdentifier, taskLabel, progress.TaskStatusCompleted, 100)
		return renderedPage, nil
	})
	if errorValue != nil {
		return nil, nil, errorValue
	}
	for index, page := range renderPages {
		pages[page] = rendered[index]
	}

	progress.Report(
		executionContext,
		25,
		"pentacam",
		"Páginas renderizadas",
	)

	// Primary strategy: locate every value through its printed label.
	progress.Report(executionContext, 27, "pentacam", "Localizando campos por rótulo")
	pageImages := map[int]image.Image{}
	for page, encoded := range pages {
		if decoded, err := ocr.DecodeImage(encoded); err == nil {
			pageImages[page] = decoded
		}
	}
	anchored, conflicts, vetoes, errorValue := readAnchored(executionContext, screens, pageImages, newNativeCtx(data, pageCount, pageImages))
	if errorValue != nil {
		return nil, nil, errorValue
	}
	executionContext = withDecodedPageImages(executionContext, pages, pageImages)
	// TKC is decided below with the focused reader, never by the generic flow
	// (its dash is a hint, not a value).
	anchoredTKC := anchored["tkc"]
	delete(anchored, "tkc")

	var extraHints []FieldHint
	values := map[string]any{}
	for key, found := range anchored {
		if found.Text != "" {
			values[key] = found.Text
		} else {
			values[key] = found.Value
		}
	}
	// A conflicting field (two screens disagree) must stay empty: block the
	// fixed-box readers from filling it with a third, unverified reading.
	for _, conflict := range conflicts {
		for key, spec := range valueKeySpec {
			if spec == conflict.Spec {
				values[key] = nil
			}
		}
	}
	// The fixed-box readers below only fill what the anchors did not read.
	hasAll := func(keys ...string) bool {
		for _, key := range keys {
			if _, ok := values[key]; !ok {
				return false
			}
		}
		return true
	}

	// provenance: which fallback reader produced each value that no anchored
	// reading or conflict covers (strategy for the C4 diagnostics only).
	provenance := map[string]FieldHint{}
	// regionFailed: fields whose fixed-box OCR region failed (key -> page). The
	// extraction carries on and a field still empty at the end is reported as
	// unreadable rather than silently missing; only cancellation aborts.
	regionFailed := map[string]int{}
	regionFailure := func(page int, err error, keys ...string) error {
		if err == nil {
			return nil
		}
		if ctxErr := executionContext.Err(); ctxErr != nil {
			return ctxErr
		}
		for _, key := range keys {
			if _, seen := regionFailed[key]; !seen {
				regionFailed[key] = page
			}
		}
		return nil
	}
	track := func(strategy string, page int, step func()) {
		before := make(map[string]any, len(values))
		for key, value := range values {
			before[key] = value
		}
		step()
		for key, value := range values {
			if old, had := before[key]; value == nil || had && old == value {
				continue
			}
			if spec, known := valueKeySpec[key]; known {
				provenance[key] = FieldHint{Spec: spec, Status: "valid", Stage: "recognition", Strategy: strategy, Page: page}
			}
		}
	}

	var read func(page int, ocrRegion pentacamOCRRegion, documentFields []pentacamDocumentField) error
	readRaw := func(page int, ocrRegion pentacamOCRRegion, documentFields []pentacamDocumentField) error {
		if pages[page] == nil {
			return nil
		}
		allRead := true
		for _, field := range documentFields {
			allRead = allRead && hasAll(field.Key)
		}
		if allRead && len(documentFields) > 0 {
			return nil
		}

		ocrTexts, errorValue := extractOCRTextsFromRegion(executionContext, pages[page], ocrRegion)
		if errorValue != nil {
			return regionFailure(page, errorValue, pentacamFieldKeys(documentFields)...)
		}

		for _, field := range documentFields {
			for _, text := range ocrTexts {
				if _, fieldAlreadyExtracted := values[field.Key]; fieldAlreadyExtracted {
					break
				}

				value, ok := parsePentacamFieldTokenFor(
					field.Key,
					text,
					field.Label,
					field.Decimal,
				)
				if !ok && field.Key == "z31_5mm_um" {
					value, ok = parsePentacamZ31(text)
				}
				if ok {
					values[field.Key] = value
				}
			}
		}
		return nil
	}

	read = func(page int, ocrRegion pentacamOCRRegion, documentFields []pentacamDocumentField) (err error) {
		track("region_text", page, func() { err = readRaw(page, ocrRegion, documentFields) })
		return err
	}

	progress.Report(
		executionContext,
		30,
		"pentacam",
		"Lendo córnea anterior",
	)

	// Página 4 — córnea anterior.
	if errorValue := read(layout.anteriorCornea, pentacamOCRRegion{X: 250, Y: 1240, W: 500, H: 310}, []pentacamDocumentField{
		{"k1_d", `\b(?:k1|ki)\b`, true},
		{"k2_d", `\bk2\b`, true},
		{"km_d", `\bkm\b`, true},
		{"astigmatism_d", `\bastig\w*`, true},
	}); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		36,
		"pentacam",
		"Lendo paquimetria",
	)

	// Página 8 — paquimetria.
	if errorValue := read(layout.pachymetry, pentacamOCRRegion{X: 1550, Y: 1400, W: 700, H: 350}, nil); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		42,
		"pentacam",
		"Lendo índices topométricos",
	)

	// Página 9 — índices topométricos.
	topometricDocumentFields := []pentacamDocumentField{
		{"isv", `\b(?:isv|15v)\b`, false},
		{"iva", `\biva\b`, true},
		{"iha", `\biha\b`, true},
		{"ki", `\bk[i1l]\b`, true},
		{"cki", `\bcki\b`, true},
	}
	topometricKeys := pentacamFieldKeys(topometricDocumentFields)
	var topometricOCRTexts []string
	if len(pages[layout.topometric]) > 0 && !hasAll(append(topometricKeys, "tkc")...) {
		topometricOCRTexts, errorValue = extractOCRTextsFromRegion(executionContext, pages[layout.topometric], pentacamOCRRegion{X: 730, Y: 2160, W: 450, H: 330})
		if errorValue = regionFailure(layout.topometric, errorValue, topometricKeys...); errorValue != nil {
			return nil, nil, errorValue
		}
	}

	track("region_text", layout.topometric, func() {
		for _, field := range topometricDocumentFields {
			if hasAll(field.Key) {
				continue
			}
			for _, text := range topometricOCRTexts {
				if value, ok := parsePentacamFieldTokenFor(field.Key, text, field.Label, field.Decimal); ok {
					values[field.Key] = value
					break
				}
			}
		}
	})

	if !hasAll("ihd") {
		value, ok, errorValue := readPentacamIHD(executionContext, pages[layout.topometric])
		if errorValue = regionFailure(layout.topometric, errorValue, "ihd"); errorValue != nil {
			return nil, nil, errorValue
		}
		if ok {
			values["ihd"] = value
			provenance["ihd"] = FieldHint{Spec: valueKeySpec["ihd"], Status: "valid", Stage: "recognition", Strategy: "ihd_rendered"}
		}
	}

	// Two independent readers: the fixed region (three PSMs) and the voted
	// label-anchored cell (combineTKC).
	focused, focusedStatus := pentacamFocusedTKC(topometricOCRTexts)
	tkc, status, strategy := combineTKC(focused, focusedStatus, anchoredTKC.Text)
	switch {
	case status == "valid" && tkc == "—":
		// A printed dash means "no classification": no value, never the
		// placeholder as a value.
		extraHints = append(extraHints, FieldHint{Spec: "tkc", Status: "not_applicable", Stage: "recognition", Strategy: "printed_dash"})
	case status == "valid":
		values["tkc"] = tkc
		provenance["tkc"] = FieldHint{Spec: "tkc", Status: "valid", Stage: "recognition", Strategy: strategy}
	case status != "missing":
		extraHints = append(extraHints, FieldHint{Spec: "tkc", Status: status, Stage: "recognition", Strategy: strategy})
	}

	progress.Report(
		executionContext,
		48,
		"pentacam",
		"Lendo BAD-D",
	)

	// Página 11 — BAD-D.
	if errorValue := read(layout.badd, pentacamOCRRegion{X: 1600, Y: 2110, W: 330, H: 130}, nil); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		52,
		"pentacam",
		"Lendo Z40 6 mm",
	)

	// Página 10 — Z40 6 mm.
	if errorValue := read(layout.z40, pentacamOCRRegion{X: 1970, Y: 2050, W: 460, H: 150}, []pentacamDocumentField{
		{"z40_6mm_um", `\bz40\b`, true},
	}); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		56,
		"pentacam",
		"Lendo profundidade da câmara anterior",
	)

	// Página 10 — profundidade da câmara anterior INTERNA.
	if errorValue := read(layout.acd, pentacamOCRRegion{X: 1990, Y: 2370, W: 440, H: 180}, []pentacamDocumentField{
		{
			"acd_internal_mm",
			`(?:prof|pot)\w*\W*cam\w*\W*ant\w*\W*\(?int`,
			true,
		},
	}); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		60,
		"pentacam",
		"Lendo ARTmax",
	)

	// Página 11 — ARTmax.
	if errorValue := read(layout.badd, pentacamOCRRegion{X: 1490, Y: 1420, W: 300, H: 150}, []pentacamDocumentField{
		{"art_max", `\bartmax\b`, false},
	}); errorValue != nil {
		return nil, nil, errorValue
	}

	progress.Report(
		executionContext,
		64,
		"pentacam",
		"Lendo Z31 coma 5 mm",
	)

	// Página 12 — Z31 da coluna 5 mm.
	if errorValue := read(layout.z31, pentacamOCRRegion{X: 1000, Y: 1500, W: 200, H: 170}, []pentacamDocumentField{
		{"z31_5mm_um", `\bz31\W*\(?coma\w*\)?`, true},
	}); errorValue != nil {
		return nil, nil, errorValue
	}

	// Segunda passada: célula numérica exata, sem inferência de decimal.
	progress.Report(
		executionContext,
		68,
		"pentacam",
		"Lendo células numéricas",
	)

	track("cell_ocr", 0, func() {
		errorValue = fillPentacamFocusedCells(executionContext, pages, values, layout, anchored, regionFailure)
	})
	if errorValue != nil {
		return nil, nil, errorValue
	}

	if _, hasThinnestPachymetry := values["thinnest_um"]; !hasThinnestPachymetry {
		value, ok, errorValue := readPentacamThinnestPachymetry(executionContext, pages[layout.pachymetry])
		if errorValue = regionFailure(layout.pachymetry, errorValue, "thinnest_um"); errorValue != nil {
			return nil, nil, errorValue
		}
		if ok {
			values["thinnest_um"] = value
			provenance["thinnest_um"] = FieldHint{Spec: valueKeySpec["thinnest_um"], Status: "valid", Stage: "recognition", Strategy: "thinnest_rendered"}
		}
	}

	if _, hasThinnestPachymetry := values["thinnest_um"]; !hasThinnestPachymetry {
		if value, ok := readPentacamThinnestPachymetryAdaptive(executionContext, pages[layout.pachymetry]); ok {
			values["thinnest_um"] = value
			provenance["thinnest_um"] = FieldHint{Spec: valueKeySpec["thinnest_um"], Status: "valid", Stage: "recognition", Strategy: "thinnest_adaptive"}
		}
	}

	if !hasAll("acd_internal_mm") {
		value, ok, errorValue := readPentacamACD(executionContext, pages[layout.acd])
		if errorValue = regionFailure(layout.acd, errorValue, "acd_internal_mm"); errorValue != nil {
			return nil, nil, errorValue
		}
		if ok {
			values["acd_internal_mm"] = value
			provenance["acd_internal_mm"] = FieldHint{Spec: valueKeySpec["acd_internal_mm"], Status: "valid", Stage: "recognition", Strategy: "acd_rendered"}
		}
	}

	progress.Report(
		executionContext,
		75,
		"pentacam",
		"Células numéricas processadas",
	)

	// BAD-D rescue determinístico:
	// - três dígitos estáveis em múltiplos thresholds
	// - separador decimal comprovado geometricamente nos pixels
	// - nenhuma inferência de casa decimal
	progress.Report(
		executionContext,
		78,
		"pentacam",
		"Validando BAD-D deterministicamente",
	)

	// Prefer the deterministic reader whenever it can prove the decimal
	// separator and each digit independently. The broad OCR reader can
	// collapse values such as 0.98 into "5" or pick a nearby annotation.
	// The broad OCR reader of the "D" cell was removed: it returned
	// well-formed but wrong values (a lone digit) when the cell was clipped.
	// Only the reader that proves the decimal separator in the pixels stays.
	if !hasAll("bad_d") {
		if value, ok := readPentacamBADDDeterministic(executionContext, pages[layout.badd]); ok {
			values["bad_d"] = value
			provenance["bad_d"] = FieldHint{Spec: valueKeySpec["bad_d"], Status: "valid", Stage: "recognition", Strategy: "badd_deterministic"}
		}
	}

	// K1 rescue determinístico:
	// mesmo decimal em >=3 thresholds e >=2 ocrRegions.
	progress.Report(
		executionContext,
		84,
		"pentacam",
		"Validando K1 deterministicamente",
	)

	if current, hasK1Value := values["k1_d"]; !hasK1Value || current == nil {
		if value, ok := readPentacamK1Deterministic(executionContext, pages[layout.anteriorCornea]); ok {
			values["k1_d"] = value
			provenance["k1_d"] = FieldHint{Spec: valueKeySpec["k1_d"], Status: "valid", Stage: "recognition", Strategy: "k1_deterministic"}
		}
	}

	progress.Report(
		executionContext,
		90,
		"pentacam",
		"Validando variações de layout",
	)

	// Rescue determinístico tolerante a pequenas variações de layout.
	// Executa somente quando o caminho local principal ainda deixou gap.
	if current, hasK1Value := values["k1_d"]; !hasK1Value || current == nil {
		if value, ok := readPentacamK1Adaptive(executionContext, pages[layout.anteriorCornea]); ok {
			values["k1_d"] = value
			provenance["k1_d"] = FieldHint{Spec: valueKeySpec["k1_d"], Status: "valid", Stage: "recognition", Strategy: "k1_adaptive"}
		}
	}

	progress.Report(
		executionContext,
		96,
		"pentacam",
		"Validando ACD interna",
	)

	if current, hasInternalChamberDepthValue := values["acd_internal_mm"]; !hasInternalChamberDepthValue || current == nil {
		if value, ok := readPentacamACDAdaptive(executionContext, pages[layout.acd]); ok {
			values["acd_internal_mm"] = value
			provenance["acd_internal_mm"] = FieldHint{Spec: valueKeySpec["acd_internal_mm"], Status: "valid", Stage: "recognition", Strategy: "acd_adaptive"}
		}
	}

	progress.Report(
		executionContext,
		100,
		"pentacam",
		"Pentacam validado",
	)

	// A key the native glyphs vetoed stays empty whatever a fixed-box or
	// deterministic reader found, unless that reader agrees with the native
	// reading that caused the veto (and differs from the vetoed OCR value): two
	// independent readers then agree. Keys resolved by the consistency pass are
	// already in anchored.
	for key, veto := range vetoes {
		if _, ok := anchored[key]; ok {
			continue
		}
		spec := valueKeySpec[key]
		if value, ok := values[key].(float64); ok && value != veto.ocr && value == veto.native {
			hint := provenance[key]
			hint.Spec, hint.Status, hint.Stage = spec, "valid", "recognition"
			if hint.Strategy == "" {
				hint.Strategy = "fixed_box"
			}
			hint.Strategy += "+native"
			provenance[key] = hint
			kept := conflicts[:0]
			for _, c := range conflicts {
				if c.Spec != spec || c.Strategy != "native_veto" {
					kept = append(kept, c)
				}
			}
			conflicts = kept
			continue
		}
		values[key] = nil
		delete(provenance, key)
	}

	conflicts = append(conflicts, crossCheckAstigmatism(values)...)

	// Failed regions only explain fields nothing else filled or described;
	// they go first so any other hint for the same spec wins the merge.
	var hints []FieldHint
	for _, key := range slices.Sorted(maps.Keys(regionFailed)) {
		spec := valueKeySpec[key]
		if values[key] != nil || spec == "" || slices.ContainsFunc(conflicts, func(c FieldHint) bool { return c.Spec == spec }) {
			continue
		}
		hints = append(hints, FieldHint{Spec: spec, Status: "unreadable", Stage: "recognition", Strategy: "region_ocr_failed", Page: regionFailed[key]})
	}
	hints = append(append(append(hints, provenanceHints(provenance, anchored, conflicts)...), buildHints(screens, anchored, conflicts)...), extraHints...)

	return map[string]any{
		"quality": values["qi"],
		"abcd_keratoconus_staging": map[string]any{
			"staging": values["abcd_staging"],
		},
		"anterior_cornea": map[string]any{
			"k1_d":          values["k1_d"],
			"k2_d":          values["k2_d"],
			"km_d":          values["km_d"],
			"astigmatism_d": values["astigmatism_d"],
			"axis_deg":      values["axis_deg"],
			"kmax_d":        values["kmax_d"],
		},
		"pachymetry": map[string]any{
			"thinnest_um":      values["thinnest_um"],
			"pupil_center_um":  values["pupil_center_um"],
			"vertex_normal_um": values["vertex_normal_um"],
		},
		"belin_ambrosio": map[string]any{
			"d":       values["bad_d"],
			"art_max": values["art_max"],
		},
		"topometric_indices_8mm": map[string]any{
			"isv": values["isv"],
			"iva": values["iva"],
			"iha": values["iha"],
			"ihd": values["ihd"],
			"ki":  values["ki"],
			"cki": values["cki"],
			"tkc": values["tkc"],
		},
		"corneal_rings": map[string]any{
			"zernike": map[string]any{
				"5mm": map[string]any{
					"z31_coma":          values["z31_5mm_um"],
					"z31_coma_axis_deg": values["z31_5mm_axis_deg"],
				},
				"6mm": map[string]any{
					"z31_coma":          values["z31_6mm_um"],
					"z31_coma_axis_deg": values["z31_6mm_axis_deg"],
				},
			},
		},
		"anterior_segment": map[string]any{
			"internal_anterior_chamber_depth_mm": values["acd_internal_mm"],
			"external_anterior_chamber_depth_mm": values["acd_external_mm"],
			"pns":                                values["pns"],
		},
		"cataract_preop": map[string]any{
			"total_corneal_z40_6mm_um": values["z40_6mm_um"],
		},
	}, hints, nil
}

// provenanceHints turns the fallback-reader strategies into hints, placed before
// the anchored/conflict hints (the last hint of a spec wins when merged), and
// skips every spec an anchored reading or a conflict already describes.
func provenanceHints(provenance map[string]FieldHint, anchored map[string]anchoredValue, conflicts []FieldHint) []FieldHint {
	covered := map[string]bool{}
	for _, found := range anchored {
		covered[found.Hint.Spec] = true
	}
	for _, conflict := range conflicts {
		covered[conflict.Spec] = true
	}
	var hints []FieldHint
	for _, hint := range provenance {
		if hint.Spec != "" && !covered[hint.Spec] {
			hints = append(hints, hint)
		}
	}
	sort.Slice(hints, func(a, b int) bool { return hints[a].Spec < hints[b].Spec })
	return hints
}

// buildHints reports, for the C4 diagnostics, which strategy read each field
// and which fields cannot exist because their screen is absent.
func buildHints(screens map[Screen]int, anchored map[string]anchoredValue, conflicts []FieldHint) []FieldHint {
	hints := append([]FieldHint(nil), conflicts...)
	for _, key := range slices.Sorted(maps.Keys(anchored)) {
		hints = append(hints, anchored[key].Hint)
	}
	for screen, fields := range screenSpecFields {
		if screens[screen] != 0 {
			continue
		}
		for _, field := range fields {
			hints = append(hints, FieldHint{Spec: field, Status: "not_applicable", Stage: "region", Screen: string(screen)})
		}
	}
	return hints
}

func parsePentacamZ31(text string) (float64, bool) {
	text = normalizePentacamText(text)
	match := regexp.MustCompile(
		`(?is)\bz31\W*\(?coma\w*\)?[^0-9+\-]{0,32}(0\.\d{3}|\d{3})\b`,
	).FindStringSubmatch(text)
	if len(match) != 2 {
		// The isolated label is sometimes OCR'd as "231". In that case,
		// use only the three digits immediately followed by the unit so the
		// angle (207°) cannot be mistaken for the Z31 value.
		match = regexp.MustCompile(`(?i)\b(\d{3})\s*(?:um|pm|µm)\b`).FindStringSubmatch(text)
		if len(match) != 2 {
			return 0, false
		}
	}

	token := match[1]
	if !strings.Contains(token, ".") {
		token = "0." + token
	}

	value, err := strconv.ParseFloat(token, 64)
	return value, err == nil && value >= -5 && value <= 5
}

func pentacamRenderTask(page int) (string, string) {
	labels := map[int]string{
		4:  "Página 4 — Córnea anterior",
		8:  "Página 8 — Paquimetria",
		9:  "Página 9 — Índices topométricos",
		10: "Página 10 — Cataract Pre-OP",
		11: "Página 11 — BAD-D / ARTmax",
		12: "Página 12 — Anéis corneanos",
	}

	return "pentacam-page-" + strconv.Itoa(page), labels[page]
}

func parsePentacamFieldNumber(text, label string, decimal bool) (float64, bool) {
	token, ok := parsePentacamFieldToken(text, label, decimal)
	if !ok {
		return 0, false
	}
	value, errorValue := strconv.ParseFloat(token, 64)
	return value, errorValue == nil
}

// parsePentacamFieldTokenFor returns the number printed after label, accepted
// only in the field's printed format (decimals, range); "0.9" for a field that
// prints two decimals is a truncated read, not a value.
func parsePentacamFieldTokenFor(key, text, label string, decimal bool) (float64, bool) {
	token, ok := parsePentacamFieldToken(text, label, decimal)
	if !ok {
		return 0, false
	}
	if spec, known := valueKeySpec[key]; known {
		if rule, found := extractionfields.RuleFor(examKey, spec); found {
			return normalizePrinted(token, rule)
		}
	}
	value, err := strconv.ParseFloat(token, 64)
	return value, err == nil
}

func parsePentacamFieldToken(text, label string, decimal bool) (string, bool) {
	text = normalizePentacamText(text)

	number := `[+-]?\d+(?:\.\d+)?`
	if decimal {
		number = `[+-]?\d+\.\d+`
	}

	re := regexp.MustCompile(
		`(?is)` + label + `[^0-9+\-]{0,8}(` + number + `)`,
	)
	match := re.FindStringSubmatch(text)
	if len(match) != 2 {
		return "", false
	}
	return match[1], true
}

// pentacamFocusedTKC returns the agreed TKC reading across OCR texts and a
// status: valid, missing (no label), unreadable (label, no strict reading) or
// conflicting (texts disagree).
func pentacamFocusedTKC(ocrTexts []string) (value string, status string) {
	labelled := false
	for _, raw := range ocrTexts {
		v, ok := tkcFromText(raw)
		if !ok {
			continue
		}
		labelled = true
		if v == "" {
			continue
		}
		if value != "" && value != v {
			return "", "conflicting"
		}
		value = v
	}
	switch {
	case value != "":
		return value, "valid"
	case labelled:
		return "", "unreadable"
	}
	return "", "missing"
}
