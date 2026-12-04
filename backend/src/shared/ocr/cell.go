package ocr

import (
	"context"
	"image"
	"os"
	"strings"
)

// Debug enables the parsers' OCR debug output on stderr (clinical readings
// and geometry only, never identity text). Read per call: config.Load may set
// it from .env after package init.
func Debug() bool { return os.Getenv("REFRATIA_OCR_DEBUG") == "1" }

// DarkOnLight inverts a cell whose background is darker than its text (white
// digits on a red out-of-norm box) so every cell is dark digits on light.
func DarkOnLight(g *image.Gray) *image.Gray {
	dark := 0
	for _, v := range g.Pix {
		if v < 128 {
			dark++
		}
	}
	if dark*2 <= len(g.Pix) {
		return g
	}
	out := image.NewGray(g.Bounds())
	for i, v := range g.Pix {
		out.Pix[i] = 255 - v
	}
	return trimDarkEdges(out)
}

// trimDarkEdges drops outer columns/rows that are mostly black: after the
// inversion of a coloured cell these are the page area around the cell, which
// the OCR would otherwise read as a glyph.
func trimDarkEdges(g *image.Gray) *image.Gray {
	b := g.Bounds()
	colMean := func(x int) int {
		sum := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			sum += int(g.GrayAt(x, y).Y)
		}
		return sum / b.Dy()
	}
	left, right := b.Min.X, b.Max.X
	for left < right-4 && colMean(left) < 80 {
		left++
	}
	for right > left+4 && colMean(right-1) < 80 {
		right--
	}
	return g.SubImage(image.Rect(left, b.Min.Y, right, b.Max.Y)).(*image.Gray)
}

// FrameWithMargin returns g on a white canvas with margin pixels around it.
func FrameWithMargin(g *image.Gray, margin int) *image.Gray {
	b := g.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx()+2*margin, b.Dy()+2*margin))
	for i := range out.Pix {
		out.Pix[i] = 255
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.SetGray(x+margin, y+margin, g.GrayAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// ThresholdDarkText binarizes g in place at threshold. A dark majority means
// light text on a dark fill, so such a cell is inverted first.
func ThresholdDarkText(g *image.Gray, threshold uint8) {
	var dark int
	for _, v := range g.Pix {
		if v < 128 {
			dark++
		}
	}
	invert := dark*2 > len(g.Pix)
	for i, v := range g.Pix {
		if invert {
			v = 255 - v
		}
		if v < threshold {
			g.Pix[i] = 0
		} else {
			g.Pix[i] = 255
		}
	}
}

// Variant is one preparation of a crop (PrepareGray at Scale, then either
// ThresholdDarkText at Threshold or AutoContrast followed by an optional
// Binarize and ThickenDark) and one tesseract mode to read it with.
type Variant struct {
	Scale     int
	Threshold uint8
	Binarize  int
	Thicken   bool
	PSM       int
	Whitelist string
	TSV       bool
}

// ReadVariants OCRs rect of img under each variant, in order, and hands every
// reading to read until it returns false. A variant whose preparation or OCR
// fails is skipped. Plain-text readings lose their trailing newlines; TSV is
// passed as tesseract printed it. How readings are voted on or accepted is
// the caller's rule.
func ReadVariants(ctx context.Context, img image.Image, rect image.Rectangle, variants []Variant, read func(Variant, string) bool) {
	type preparation struct {
		scale     int
		threshold uint8
		binarize  int
		thicken   bool
	}
	prepared := map[preparation][]byte{}
	for _, variant := range variants {
		key := preparation{variant.Scale, variant.Threshold, variant.Binarize, variant.Thicken}
		encoded, ok := prepared[key]
		if !ok {
			gray := PrepareGray(img, rect, variant.Scale, 0)
			if variant.Threshold > 0 {
				ThresholdDarkText(gray, variant.Threshold)
			} else {
				AutoContrast(gray)
				if variant.Binarize > 0 {
					gray = Binarize(gray, variant.Binarize)
				}
				if variant.Thicken {
					gray = ThickenDark(gray)
				}
			}
			var err error
			if encoded, err = EncodePNG(gray); err != nil {
				continue
			}
			prepared[key] = encoded
		}
		text, err := Recognize(ctx, encoded, variant.PSM, variant.Whitelist, variant.TSV)
		if err != nil {
			continue
		}
		if !variant.TSV {
			text = strings.TrimRight(text, "\n")
		}
		if !read(variant, text) {
			return
		}
	}
}
