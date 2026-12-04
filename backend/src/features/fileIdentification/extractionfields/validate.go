// Package extractionfields owns field_spec.json, the per-field domain of every
// exam (unit, kind, plausible range, printed decimals, device step, protocol
// role, app paths). It validates extracted clinical values against it and
// emits the C4 per-field diagnostics; the benchmark scores through Catalog.
package extractionfields

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"refratia/backend/src/shared/profiling"
	"sort"
	"strings"
	"time"
)

//go:embed field_spec.json
var specJSON []byte

// FieldSpec is one field of field_spec.json. DeviceStep is the grid the
// device prints the value on (refraction: 0.25 D), 0 when there is none.
type FieldSpec struct {
	Label           string      `json:"label"` // Portuguese display name
	Unit            string      `json:"unit"`
	Kind            string      `json:"kind"`
	DecimalsPrinted *int        `json:"decimals_printed"`
	PlausibleRange  *[2]float64 `json:"plausible_range"`
	DeviceStep      float64     `json:"device_step"`
	ProtocolRole    string      `json:"protocol_role"`
	AppPaths        [][]string  `json:"app_paths"`
}

// Spec is field_spec.json: the fields of each exam type. Protocol status
// lives in examtype.
type Spec struct {
	Fields map[string]map[string]FieldSpec `json:"fields"`
}

// Catalog is the parsed field_spec.json. Read-only.
var Catalog = loadSpec()

// Diagnostic is one C4 entry. Identity fields never appear here, so RawText
// (the offending value, clinical only) is allowed; Error is always templated.
type Diagnostic struct {
	FileSHA256 string `json:"file_sha256"`
	ExamType   string `json:"exam_type"`
	Eye        string `json:"eye"`
	Field      string `json:"field"`
	Status     string `json:"status"`
	Stage      string `json:"stage"`
	Page       int    `json:"page,omitempty"`
	Screen     string `json:"screen,omitempty"`
	Strategy   string `json:"strategy,omitempty"`
	BBox       []int  `json:"bbox,omitempty"`
	BBoxUnits  string `json:"bbox_units,omitempty"`
	Votes      int    `json:"votes,omitempty"`
	Candidates int    `json:"candidates,omitempty"`
	RawText    string `json:"raw_text,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Map renders the diagnostic in the shape stored inside the analysis payload.
func (d Diagnostic) Map() map[string]any {
	raw, _ := json.Marshal(d)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

type located struct {
	field string
	spec  FieldSpec
	path  []string // below eyes/<EYE>
}

func loadSpec() *Spec {
	var spec Spec
	if err := json.Unmarshal(specJSON, &spec); err != nil {
		panic("extractionfields: bad field_spec.json: " + err.Error())
	}
	return &spec
}

// eyePath returns the part of an app path below eyes/<EYE>; ok is false for
// paths that are not per eye.
func eyePath(p []string) ([]string, bool) {
	// ["exams", key, "eyes", "<EYE>", ...rest]
	if len(p) < 5 || p[2] != "eyes" || p[3] != "<EYE>" {
		return nil, false
	}
	return p[4:], true
}

var locations = buildLocations()

func buildLocations() map[string][]located {
	out := map[string][]located{}
	for examKey, fields := range Catalog.Fields {
		byPath := map[string]located{}
		for name, spec := range fields {
			for _, p := range spec.AppPaths {
				rest, ok := eyePath(p)
				if !ok {
					continue
				}
				id := strings.Join(rest, "/")
				// Several spec fields may share one app path (a compound
				// value): the one with the most printed decimals is the value.
				if prev, ok := byPath[id]; ok && decimals(prev.spec) >= decimals(spec) {
					continue
				}
				byPath[id] = located{field: name, spec: spec, path: rest}
			}
		}
		list := make([]located, 0, len(byPath))
		for _, l := range byPath {
			list = append(list, l)
		}
		sort.Slice(list, func(i, j int) bool {
			return strings.Join(list[i].path, "/") < strings.Join(list[j].path, "/")
		})
		out[examKey] = list
	}
	return out
}

func decimals(s FieldSpec) int {
	if s.DecimalsPrinted == nil {
		return -1
	}
	return *s.DecimalsPrinted
}

func lookup(root map[string]any, path []string) (any, bool) {
	var cur any = root
	for _, k := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[k]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func remove(root map[string]any, path []string) {
	cur := root
	for _, k := range path[:len(path)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, path[len(path)-1])
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func onGrid(v, step float64) bool {
	q := v / step
	return math.Abs(q-math.Round(q)) < 1e-6
}

// check returns "" when the value is acceptable, otherwise a templated error.
func check(l located, v any) string {
	switch l.spec.Kind {
	case "num", "int":
		n, ok := toFloat(v)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return "tipo de valor inesperado para o campo"
		}
		if r := l.spec.PlausibleRange; r != nil && (n < r[0] || n > r[1]) {
			return "valor fora do intervalo plausível do campo"
		}
		if d := decimals(l.spec); d >= 0 {
			scaled := n * math.Pow(10, float64(d))
			if math.Abs(scaled-math.Round(scaled)) > 1e-6 {
				return "valor incompatível com as casas decimais impressas"
			}
		}
		if step := l.spec.DeviceStep; step > 0 && !onGrid(n, step) {
			return "valor fora do passo impresso pelo dispositivo"
		}
	case "date":
		if s, ok := v.(string); !ok {
			return "tipo de valor inesperado para o campo"
		} else if _, err := time.Parse("2006-01-02", s); err != nil {
			return "data inválida (esperado AAAA-MM-DD)"
		}
	case "str":
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return "texto vazio"
		}
	}
	return ""
}

// ValidateEyes validates the listed eyes of exam (the value of
// analysis.exams[examKey]) in place: values that fail validation are removed
// (never coerced) and reported as unreadable/validation. Every spec field of
// the exam gets exactly one diagnostic per eye: valid, missing or unreadable.
func ValidateEyes(fileSHA256, examKey string, exam map[string]any, eyeNames []string) []Diagnostic {
	defer profiling.Start(context.Background(), "validate.extractionfields.ValidateEyes").End(nil) // ctx-less: attributed by time
	locs := locations[examKey]
	eyes, _ := exam["eyes"].(map[string]any)
	var out []Diagnostic
	for _, eyeName := range eyeNames {
		eye, _ := eyes[eyeName].(map[string]any)
		if eye == nil {
			continue
		}
		for _, l := range locs {
			d := Diagnostic{FileSHA256: fileSHA256, ExamType: examKey, Eye: eyeName, Field: l.field}
			v, present := lookup(eye, l.path)
			if !present || v == nil {
				d.Status, d.Stage = "missing", "mapping"
			} else if msg := check(l, v); msg != "" {
				d.Status, d.Stage, d.Error = "unreadable", "validation", msg
				d.RawText = fmt.Sprint(v)
				remove(eye, l.path)
			} else {
				d.Status, d.Stage = "valid", "validation"
			}
			out = append(out, d)
		}
	}
	return out
}

// Field is one storable spec field of an exam: its spec name, display label,
// kind, unit, printed decimals and its canonical app path below eyes/<EYE>.
type Field struct {
	Name     string
	Label    string
	Kind     string
	Unit     string
	Decimals int
	Path     []string
}

// Fields lists, sorted by name, the spec fields of examKey that the app can
// store (fields without an app path are skipped).
func Fields(examKey string) []Field {
	out := []Field{}
	for name, spec := range Catalog.Fields[examKey] {
		for _, p := range spec.AppPaths {
			if rest, ok := eyePath(p); ok {
				out = append(out, Field{Name: name, Label: spec.Label, Kind: spec.Kind, Unit: spec.Unit, Decimals: decimals(spec), Path: rest})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Rule is the printed format of one field, for extractors that need to
// normalise raw OCR text (how many decimals the device prints, the plausible
// range, whether it is an integer).
type Rule struct {
	Kind     string // "num" | "int" | "str" | "date"
	Decimals int    // printed decimals; 0 for int, -1 when unknown
	Min, Max float64
	HasRange bool
}

// RuleFor returns the printed-format rule of a spec field.
func RuleFor(examKey, field string) (Rule, bool) {
	spec, ok := Catalog.Fields[examKey][field]
	if !ok {
		return Rule{}, false
	}
	r := Rule{Kind: spec.Kind, Decimals: decimals(spec)}
	if spec.Kind == "int" {
		r.Decimals = 0
	}
	if spec.PlausibleRange != nil {
		r.Min, r.Max, r.HasRange = spec.PlausibleRange[0], spec.PlausibleRange[1], true
	}
	return r, true
}

// Hint is what an extractor knows about how it read (or why it could not read)
// a field; ApplyHint merges it into the validation diagnostic of that field.
type Hint struct {
	Spec       string // field name in field_spec.json
	Status     string // "valid" | "not_applicable" | "conflicting" (others come from validation)
	Stage      string
	Screen     string
	Page       int
	Strategy   string
	BBox       [4]int // x, y, w, h in px at 300 dpi
	Votes      int
	Candidates int
}

// ApplyHint enriches d with the extractor's hint. A hint can turn a missing
// field into not_applicable (its screen is absent from the report); it never
// turns a failed validation into a success.
func ApplyHint(d *Diagnostic, h Hint) {
	switch {
	case h.Status == "not_applicable" && d.Status == "missing":
		d.Status, d.Stage = "not_applicable", h.Stage
		d.Screen = h.Screen
	case h.Status == "unreadable" && d.Status == "missing":
		// The label was found but the cell could not be trusted.
		d.Status, d.Stage = "unreadable", h.Stage
		d.Screen, d.Page, d.Strategy = h.Screen, h.Page, h.Strategy
	case h.Status == "conflicting" && d.Status == "missing":
		// Two readings (screens/strategies) disagreed: nothing was emitted.
		d.Status, d.Stage = "conflicting", h.Stage
		d.Screen, d.Page, d.Strategy, d.Candidates = h.Screen, h.Page, h.Strategy, h.Candidates
	case d.Status == "valid" || d.Status == "unreadable":
		d.Screen, d.Page, d.Strategy = h.Screen, h.Page, h.Strategy
		d.Votes, d.Candidates = h.Votes, h.Candidates
		if h.BBox != [4]int{} {
			d.BBox, d.BBoxUnits = h.BBox[:], "px@300dpi"
		}
		if d.Status == "unreadable" {
			d.Stage = "validation"
		}
	}
}
