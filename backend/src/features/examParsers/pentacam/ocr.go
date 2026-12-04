package pentacam

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"refratia/backend/src/shared/profiling"
	"strings"

	"refratia/backend/src/shared/ocr"
)

type pentacamOCRRegion struct {
	X, Y, W, H int
}

type decodedPagesKey struct{}

// withDecodedPageImages lets the region readers crop from the pages extractPDF has
// already decoded instead of decoding the 450 dpi PNG again for every region.
// A page is matched by identity (its PNG's backing array): the readers get the
// very slices held in extractPDF's pages map. Anything else is decoded as before.
func withDecodedPageImages(ctx context.Context, pages map[int][]byte, images map[int]image.Image) context.Context {
	decodedImagesByPageData := make(map[*byte]image.Image, len(images))
	for page, data := range pages {
		if decoded := images[page]; decoded != nil && len(data) > 0 {
			decodedImagesByPageData[&data[0]] = decoded
		}
	}
	return context.WithValue(ctx, decodedPagesKey{}, decodedImagesByPageData)
}

func findDecodedPageImage(ctx context.Context, pageData []byte) image.Image {
	if decodedImagesByPageData, _ := ctx.Value(decodedPagesKey{}).(map[*byte]image.Image); len(pageData) > 0 {
		return decodedImagesByPageData[&pageData[0]]
	}
	return nil
}

func cropPentacamFixedRegionToPNG(ctx context.Context, data []byte, ocrRegion pentacamOCRRegion) ([]byte, error) {
	img, r, err := pentacamRegion(ctx, data, ocrRegion)
	if err != nil {
		return nil, err
	}
	return encodeRegionPNG(img, r)
}

// pentacamRegion resolves ocrRegion (A4 coordinates at 300 dpi) on the page
// render, scaled to the render's actual size.
func pentacamRegion(ctx context.Context, data []byte, ocrRegion pentacamOCRRegion) (image.Image, image.Rectangle, error) {
	span := profiling.Start(context.Background(), "preprocess.pentacam_region") // ctx-less: the summary attributes it by time
	defer span.End(nil)
	img := findDecodedPageImage(ctx, data)
	span.Set("reused", img != nil)
	if img == nil {
		var err error
		if img, _, err = image.Decode(bytes.NewReader(data)); err != nil {
			return nil, image.Rectangle{}, err
		}
	}

	b := img.Bounds()
	sx := float64(b.Dx()) / 2480.0
	sy := float64(b.Dy()) / 3508.0

	r := image.Rect(
		int(float64(ocrRegion.X)*sx),
		int(float64(ocrRegion.Y)*sy),
		int(float64(ocrRegion.X+ocrRegion.W)*sx),
		int(float64(ocrRegion.Y+ocrRegion.H)*sy),
	).Intersect(b)

	if r.Empty() {
		return nil, image.Rectangle{}, fmt.Errorf("ocrRegion vazio")
	}
	return img, r, nil
}

func encodeRegionPNG(img image.Image, r image.Rectangle) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), img, r.Min, draw.Src)

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func extractOCRTextsFromRegion(ctx context.Context, page []byte, ocrRegion pentacamOCRRegion) ([]string, error) {
	image, err := cropPentacamFixedRegionToPNG(ctx, page, ocrRegion)
	if err != nil {
		return nil, err
	}

	result := make([]string, 0, 3)
	var failure error
	for _, psm := range []int{6, 11, 12} {
		text, err := ocr.Recognize(ctx, image, psm, "", false)
		if err != nil {
			failure = fmt.Errorf("tesseract OCR region (psm %d): %w", psm, err)
			continue
		}
		if text = strings.TrimSpace(text); text != "" {
			result = append(result, text)
		}
	}
	// A region that read nothing because tesseract failed (e.g. a timeout
	// under load) is an error, not an empty region; one mode failing while
	// another read text is not.
	if len(result) == 0 && failure != nil {
		return nil, failure
	}
	return result, nil
}
