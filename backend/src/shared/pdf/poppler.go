package pdf

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"refratia/backend/src/shared/profiling"
	"refratia/backend/src/shared/subprocess"
)

// Inspect returns the number of pages and the document text layer.
//
// It uses Poppler's pdfinfo and pdftotext executables.
func Inspect(ctx context.Context, data []byte) (pages int, textLayer string, err error) {
	span := profiling.Start(ctx, "pdf.inspect").Caller("/shared/pdf.")
	defer func() { span.Set("pages", pages).End(err) }()

	info, err := subprocess.RunOnFile(ctx, profiling.Start(ctx, "proc.pdfinfo"), data, "refratia-pdf-*.pdf", "pdfinfo",
		func(path string) []string { return []string{path} })
	if err != nil {
		return 0, "", err
	}
	for _, line := range strings.Split(string(info), "\n") {
		if strings.HasPrefix(line, "Pages:") {
			pages, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pages:")))
		}
	}
	if pages < 1 {
		return 0, "", fmt.Errorf("número de páginas não identificado")
	}

	text, err := subprocess.RunOnFile(ctx, profiling.Start(ctx, "proc.pdftotext"), data, "refratia-pdf-*.pdf", "pdftotext",
		func(path string) []string { return []string{"-layout", path, "-"} })
	if err != nil {
		return 0, "", err
	}
	return pages, string(text), nil
}

// RenderPageAtDPI renders one PDF page as a PNG.
func RenderPageAtDPI(ctx context.Context, data []byte, page, dpi int) (png []byte, err error) {
	span := profiling.Start(ctx, "pdf.render").Caller("/shared/pdf.").Set("dpi", dpi).Set("pages", 1)
	defer func() { span.End(err) }()

	directory, err := os.MkdirTemp("", "refratia-page-png-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	prefix := filepath.Join(directory, "page")

	procSpan := profiling.Start(ctx, "proc.pdftoppm").Set("dpi", dpi).Set("pages", 1)
	if _, err := subprocess.RunOnFile(ctx, procSpan, data, "refratia-page-*.pdf", "pdftoppm", func(path string) []string {
		return []string{"-f", strconv.Itoa(page), "-singlefile", "-r", strconv.Itoa(dpi), path, prefix}
	}); err != nil {
		return nil, err
	}

	// Raw PPM, re-encoded in Go: see pngFromPPM.
	ppmData, err := os.ReadFile(prefix + ".ppm")
	if err != nil {
		return nil, fmt.Errorf("página %d: %w", page, err)
	}
	return timedPNGFromPPM(ctx, ppmData)
}

// RenderPagesAtDPI renders pages 1..pages as PNGs with a single pdftoppm call.
func RenderPagesAtDPI(ctx context.Context, data []byte, pages, dpi int) (images [][]byte, err error) {
	span := profiling.Start(ctx, "pdf.render").Caller("/shared/pdf.").Set("dpi", dpi).Set("pages", pages)
	defer func() { span.End(err) }()

	directory, err := os.MkdirTemp("", "refratia-png-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	prefix := filepath.Join(directory, "page")

	procSpan := profiling.Start(ctx, "proc.pdftoppm").Set("dpi", dpi).Set("pages", pages)
	if _, err := subprocess.RunOnFile(ctx, procSpan, data, "refratia-pages-*.pdf", "pdftoppm", func(path string) []string {
		return []string{"-r", strconv.Itoa(dpi), path, prefix}
	}); err != nil {
		return nil, err
	}

	images = make([][]byte, 0, pages)
	for page := 1; page <= pages; page++ {
		// pdftoppm zero-pads the page number to the width of the page count
		// (page-01.ppm for a 12-page PDF). Raw PPM, re-encoded in Go: see
		// pngFromPPM.
		ppmData, err := os.ReadFile(fmt.Sprintf("%s-%0*d.ppm", prefix, len(strconv.Itoa(pages)), page))
		if err != nil {
			return nil, fmt.Errorf("página %d: %w", page, err)
		}
		image, err := timedPNGFromPPM(ctx, ppmData)
		if err != nil {
			return nil, fmt.Errorf("página %d: %w", page, err)
		}
		images = append(images, image)
	}
	return images, nil
}

func timedPNGFromPPM(ctx context.Context, ppmData []byte) ([]byte, error) {
	span := profiling.Start(ctx, "preprocess.ppm_to_png").Set("ppm_bytes", len(ppmData))
	png, err := pngFromPPM(ppmData)
	span.End(err)
	return png, err
}
