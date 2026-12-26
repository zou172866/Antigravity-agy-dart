package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ScreenshotMetric struct {
	Label    string  `json:"label"`
	Path     string  `json:"path"`
	Bytes    int64   `json:"bytes"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	MeanLuma float64 `json:"mean_luma"`
	StdLuma  float64 `json:"std_luma"`
	P95Grad  float64 `json:"p95_grad"`
	P99Grad  float64 `json:"p99_grad"`
	Blank    bool    `json:"blank"`
	Blurry   bool    `json:"blurry"`
	Error    string  `json:"error,omitempty"`
}

type ContactSheetItem struct {
	Label string
	Path  string
}

func loadPNG(path string) (image.Image, int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fi.Size(), err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fi.Size(), err
	}
	return img, fi.Size(), nil
}

func pixelLuma(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	rf := float64(r) / 257.0
	gf := float64(g) / 257.0
	bf := float64(b) / 257.0
	return 0.2126*rf + 0.7152*gf + 0.0722*bf
}

func inspectPNG(label, path string) ScreenshotMetric {
	return inspectPNGWithThresholds(label, path, 1.5, 8.0)
}

func inspectPNGWithThresholds(label, path string, minStd, minP99 float64) ScreenshotMetric {
	m := ScreenshotMetric{Label: label, Path: path}
	img, size, err := loadPNG(path)
	if err != nil {
		m.Error = err.Error()
		m.Blank = true
		m.Bytes = size
		return m
	}
	m.Bytes = size
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	m.Width = w
	m.Height = h
	if w <= 1 || h <= 1 || size < 128 {
		m.Blank = true
		m.Blurry = true
		return m
	}

	step := 1
	if w*h > 1920*1080 {
		step = 2
	}
	sw := (w + step - 1) / step
	sh := (h + step - 1) / step
	luma := make([]float64, sw*sh)
	var sum, sumSq float64
	n := 0
	for y := 0; y < sh; y++ {
		py := bounds.Min.Y + y*step
		for x := 0; x < sw; x++ {
			px := bounds.Min.X + x*step
			l := pixelLuma(img.At(px, py))
			luma[y*sw+x] = l
			sum += l
			sumSq += l * l
			n++
		}
	}
	if n > 0 {
		mean := sum / float64(n)
		variance := sumSq/float64(n) - mean*mean
		if variance < 0 {
			variance = 0
		}
		m.MeanLuma = round2(mean)
		m.StdLuma = round2(math.Sqrt(variance))
	}

	grads := make([]float64, 0, sw*sh)
	for y := 0; y < sh-1; y++ {
		row := y * sw
		next := (y + 1) * sw
		for x := 0; x < sw-1; x++ {
			gx := math.Abs(luma[row+x+1] - luma[row+x])
			gy := math.Abs(luma[next+x] - luma[row+x])
			g := gx + gy
			grads = append(grads, g)
		}
	}
	if len(grads) > 0 {
		sort.Float64s(grads)
		m.P95Grad = round2(percentile(grads, 0.95))
		m.P99Grad = round2(percentile(grads, 0.99))
	}

	m.Blank = m.StdLuma < minStd
	m.Blurry = m.P99Grad < minP99
	return m
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Floor(p * float64(len(sorted)-1)))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func pngDiffRatio(pathA, pathB string) (float64, int, int, error) {
	imgA, _, err := loadPNG(pathA)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("decode %s: %w", pathA, err)
	}
	imgB, _, err := loadPNG(pathB)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("decode %s: %w", pathB, err)
	}
	bA, bB := imgA.Bounds(), imgB.Bounds()
	wA, hA := bA.Dx(), bA.Dy()
	wB, hB := bB.Dx(), bB.Dy()
	if wA <= 0 || hA <= 0 || wB <= 0 || hB <= 0 {
		return 0, 0, 0, fmt.Errorf("empty image bounds")
	}
	maxW := wA
	if wB > maxW {
		maxW = wB
	}
	maxH := hA
	if hB > maxH {
		maxH = hB
	}
	diffCount := 0
	total := maxW * maxH
	for y := 0; y < maxH; y++ {
		inYA := y < hA
		inYB := y < hB
		for x := 0; x < maxW; x++ {
			if !inYA || !inYB || x >= wA || x >= wB {
				diffCount++
				continue
			}
			r1, g1, b1, a1 := imgA.At(bA.Min.X+x, bA.Min.Y+y).RGBA()
			r2, g2, b2, a2 := imgB.At(bB.Min.X+x, bB.Min.Y+y).RGBA()
			if absDiffU8(r1, r2) > 6 || absDiffU8(g1, g2) > 6 || absDiffU8(b1, b2) > 6 || absDiffU8(a1, a2) > 6 {
				diffCount++
			}
		}
	}
	return float64(diffCount) / float64(total), diffCount, total, nil
}

func absDiffU8(a, b uint32) int {
	d := int(a>>8) - int(b>>8)
	if d < 0 {
		return -d
	}
	return d
}

func detectCardBounds(path string, bg color.RGBA) (image.Rectangle, bool, error) {
	img, _, err := loadPNG(path)
	if err != nil {
		return image.Rectangle{}, false, err
	}
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			dr := int(r>>8) - int(bg.R)
			dg := int(g>>8) - int(bg.G)
			db := int(bl>>8) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > 70 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return image.Rectangle{}, false, nil
	}
	return image.Rect(minX-b.Min.X, minY-b.Min.Y, maxX-b.Min.X+1, maxY-b.Min.Y+1), true, nil
}

func renderContactSheet(items []ContactSheetItem, outPath string) error {
	valid := make([]struct {
		label string
		img   image.Image
	}, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.Path) == "" {
			continue
		}
		img, _, err := loadPNG(it.Path)
		if err != nil {
			continue
		}
		valid = append(valid, struct {
			label string
			img   image.Image
		}{label: it.Label, img: img})
	}
	if len(valid) == 0 {
		return fmt.Errorf("no valid PNG screenshots to assemble into contact sheet")
	}

	const (
		cols    = 2
		cellW   = 880
		cellH   = 560
		headerH = 34
		pad     = 24
		gap     = 20
		titleH  = 44
	)
	rows := (len(valid) + cols - 1) / cols
	sheetW := pad*2 + cols*cellW + (cols-1)*gap
	sheetH := pad*2 + titleH + rows*(cellH+headerH) + (rows-1)*gap

	canvas := image.NewRGBA(image.Rect(0, 0, sheetW, sheetH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{26, 28, 34, 255}}, image.Point{}, draw.Src)

	drawText(canvas, pad, pad+10, 2, color.RGBA{235, 238, 245, 255}, "AGY-DART DESKTOP E2E CONTACT SHEET")

	for i, v := range valid {
		c := i % cols
		r := i / cols
		ox := pad + c*(cellW+gap)
		oy := pad + titleH + r*(cellH+headerH+gap)

		fillRect(canvas, ox, oy, cellW, headerH, color.RGBA{38, 42, 52, 255})
		fillRect(canvas, ox, oy+headerH, cellW, cellH, color.RGBA{46, 50, 58, 255})
		drawBorder(canvas, ox, oy, cellW, headerH+cellH, color.RGBA{86, 94, 112, 255})

		label := strings.ToUpper(fmt.Sprintf("%02d  %s (%dx%d)", i+1, v.label, v.img.Bounds().Dx(), v.img.Bounds().Dy()))
		drawText(canvas, ox+12, oy+10, 2, color.RGBA{228, 233, 242, 255}, label)

		fitDraw(canvas, v.img, image.Rect(ox+8, oy+headerH+8, ox+cellW-8, oy+headerH+cellH-8))
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, canvas)
}

func fillRect(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	r := image.Rect(x, y, x+w, y+h).Intersect(dst.Bounds())
	draw.Draw(dst, r, &image.Uniform{c}, image.Point{}, draw.Src)
}

func drawBorder(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	fillRect(dst, x, y, w, 1, c)
	fillRect(dst, x, y+h-1, w, 1, c)
	fillRect(dst, x, y, 1, h, c)
	fillRect(dst, x+w-1, y, 1, h, c)
}

func fitDraw(dst *image.RGBA, src image.Image, box image.Rectangle) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	bw, bh := box.Dx(), box.Dy()
	if sw <= 0 || sh <= 0 || bw <= 0 || bh <= 0 {
		return
	}
	scale := math.Min(float64(bw)/float64(sw), float64(bh)/float64(sh))
	if scale > 2.0 {
		scale = 2.0
	}
	dw := int(math.Round(float64(sw) * scale))
	dh := int(math.Round(float64(sh) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	ox := box.Min.X + (bw-dw)/2
	oy := box.Min.Y + (bh-dh)/2

	if math.Abs(scale-1.0) < 0.001 {
		draw.Draw(dst, image.Rect(ox, oy, ox+dw, oy+dh), src, sb.Min, draw.Over)
		return
	}
	if scale > 1.0 {
		for y := 0; y < dh; y++ {
			sy := sb.Min.Y + int(float64(y)/scale)
			if sy >= sb.Max.Y {
				sy = sb.Max.Y - 1
			}
			for x := 0; x < dw; x++ {
				sx := sb.Min.X + int(float64(x)/scale)
				if sx >= sb.Max.X {
					sx = sb.Max.X - 1
				}
				dst.Set(ox+x, oy+y, src.At(sx, sy))
			}
		}
		return
	}
	for y := 0; y < dh; y++ {
		fy := float64(y) / scale
		y0 := sb.Min.Y + int(math.Floor(fy))
		y1 := y0 + 1
		if y1 >= sb.Max.Y {
			y1 = sb.Max.Y - 1
		}
		wy := fy - math.Floor(fy)
		for x := 0; x < dw; x++ {
			fx := float64(x) / scale
			x0 := sb.Min.X + int(math.Floor(fx))
			x1 := x0 + 1
			if x1 >= sb.Max.X {
				x1 = sb.Max.X - 1
			}
			wx := fx - math.Floor(fx)
			c00 := color.RGBAModel.Convert(src.At(x0, y0)).(color.RGBA)
			c10 := color.RGBAModel.Convert(src.At(x1, y0)).(color.RGBA)
			c01 := color.RGBAModel.Convert(src.At(x0, y1)).(color.RGBA)
			c11 := color.RGBAModel.Convert(src.At(x1, y1)).(color.RGBA)
			lerp := func(a, b, c, d uint8) uint8 {
				top := float64(a)*(1-wx) + float64(b)*wx
				bot := float64(c)*(1-wx) + float64(d)*wx
				return uint8(math.Round(top*(1-wy) + bot*wy))
			}
			dst.SetRGBA(ox+x, oy+y, color.RGBA{
				R: lerp(c00.R, c10.R, c01.R, c11.R),
				G: lerp(c00.G, c10.G, c01.G, c11.G),
				B: lerp(c00.B, c10.B, c01.B, c11.B),
				A: 255,
			})
		}
	}
}

func drawText(dst *image.RGBA, x, y, scale int, col color.RGBA, text string) {
	cx := x
	for _, r := range text {
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7['?']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for bit := 0; bit < 5; bit++ {
				if (bits>>(4-bit))&1 == 1 {
					fillRect(dst, cx+bit*scale, y+row*scale, scale, scale, col)
				}
			}
		}
		cx += 6 * scale
	}
}

var font5x7 = map[rune][7]byte{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'/': {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'#': {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x06, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'x': {0x00, 0x00, 0x11, 0x0A, 0x04, 0x0A, 0x11},
	'a': {0x00, 0x00, 0x0E, 0x01, 0x0F, 0x11, 0x0F},
	'b': {0x10, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x1E},
	'c': {0x00, 0x00, 0x0E, 0x10, 0x10, 0x11, 0x0E},
	'd': {0x01, 0x01, 0x0F, 0x11, 0x11, 0x11, 0x0F},
	'e': {0x00, 0x00, 0x0E, 0x11, 0x1F, 0x10, 0x0E},
	'f': {0x06, 0x09, 0x08, 0x1C, 0x08, 0x08, 0x08},
	'g': {0x00, 0x0F, 0x11, 0x11, 0x0F, 0x01, 0x0E},
	'h': {0x10, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x11},
	'i': {0x04, 0x00, 0x0C, 0x04, 0x04, 0x04, 0x0E},
	'k': {0x10, 0x10, 0x12, 0x14, 0x18, 0x14, 0x12},
	'l': {0x0C, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'm': {0x00, 0x00, 0x1A, 0x15, 0x15, 0x15, 0x15},
	'n': {0x00, 0x00, 0x1E, 0x11, 0x11, 0x11, 0x11},
	'o': {0x00, 0x00, 0x0E, 0x11, 0x11, 0x11, 0x0E},
	'p': {0x00, 0x00, 0x1E, 0x11, 0x1E, 0x10, 0x10},
	'q': {0x00, 0x00, 0x0F, 0x11, 0x0F, 0x01, 0x01},
	'r': {0x00, 0x00, 0x16, 0x19, 0x10, 0x10, 0x10},
	's': {0x00, 0x00, 0x0F, 0x10, 0x0E, 0x01, 0x1E},
	't': {0x08, 0x08, 0x1C, 0x08, 0x08, 0x09, 0x06},
	'u': {0x00, 0x00, 0x11, 0x11, 0x11, 0x13, 0x0D},
	'v': {0x00, 0x00, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'w': {0x00, 0x00, 0x11, 0x11, 0x15, 0x15, 0x0A},
	'y': {0x00, 0x00, 0x11, 0x11, 0x0F, 0x01, 0x0E},
	'z': {0x00, 0x00, 0x1F, 0x02, 0x04, 0x08, 0x1F},
}
