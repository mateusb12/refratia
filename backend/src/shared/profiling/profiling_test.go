package profiling

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// useOutput points the package at f (nil = profiling off) for this test,
// whatever REFRATIA_PROFILE says.
func useOutput(t *testing.T, f *os.File) {
	previous := output
	output = func() *os.File { return f }
	t.Cleanup(func() { output = previous })
}

func TestDisabledIsNoOp(t *testing.T) {
	useOutput(t, nil)
	ctx := WithDoc(WithRequest(context.Background(), "r", "analyze", "p1/analyze"), 0)
	span := Start(ctx, "x").Caller().Set("k", 1)
	if span != nil {
		t.Fatal("Start must return nil when disabled")
	}
	Annotate(span.Into(ctx), "wait_ms", 1.0)
	span.EndCmd(exec.Command("true"), nil)
	span.End(errors.New("e"))
	phases := StartPhases(ctx, "p")
	phases.Next("a")
	phases.End()
}

// Enabled: one JSON line per span, tagged with request and document, and an
// error is recorded only as its class, never its text (it may hold a path).
func TestEnabledWritesTaggedLinesWithoutErrorText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	useOutput(t, f)

	ctx := WithDoc(WithRequest(context.Background(), "r1", "analyze", "p1/analyze"), 2)
	span := Start(ctx, "ocr")
	Annotate(span.Into(ctx), "psm", 6)
	span.End(errors.New("/data/PACIENTE SECRETO.pdf: boom"))
	phases := StartPhases(ctx, "h")
	phases.Next("a")
	phases.Next("b")
	phases.End()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRETO") || strings.Contains(string(raw), "boom") {
		t.Fatalf("error text leaked into the profile: %s", raw)
	}
	var lines []record
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		var line record
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("%v: %s", err, scanner.Bytes())
		}
		lines = append(lines, line)
	}
	if len(lines) != 3 {
		t.Fatalf("want 3 lines (ocr, h.a, h.b), got %d: %s", len(lines), raw)
	}
	ocr := lines[0]
	if ocr.Stage != "ocr" || ocr.Outcome != "error" || ocr.Req != "r1" || ocr.Kind != "analyze" || ocr.Label != "p1/analyze" ||
		ocr.Doc == nil || *ocr.Doc != 2 || ocr.Attrs["psm"] != 6.0 {
		t.Fatalf("unexpected span line: %+v", ocr)
	}
	if lines[1].Stage != "h.a" || lines[2].Stage != "h.b" || lines[1].Outcome != "ok" {
		t.Fatalf("phases: %+v %+v", lines[1], lines[2])
	}
}

func TestOutcome(t *testing.T) {
	for err, want := range map[error]string{nil: "ok", context.Canceled: "canceled", context.DeadlineExceeded: "timeout", errors.New("x"): "error"} {
		if got := Outcome(err); got != want {
			t.Fatalf("Outcome(%v) = %s, want %s", err, got, want)
		}
	}
}
