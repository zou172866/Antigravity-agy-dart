package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type CompareRowSpec struct {
	Caption     string `json:"caption"`
	BeforePath  string `json:"before_path"`
	AfterPath   string `json:"after_path"`
	BeforeLabel string `json:"before_label,omitempty"`
	AfterLabel  string `json:"after_label,omitempty"`
}

type CompareSpecDoc struct {
	Title    string           `json:"title,omitempty"`
	Subtitle string           `json:"subtitle,omitempty"`
	Width    int              `json:"width,omitempty"`
	Scale    int              `json:"scale,omitempty"`
	Rows     []CompareRowSpec `json:"rows"`
}

type ComparePairResult struct {
	Caption     string  `json:"caption"`
	BeforePath  string  `json:"before_path"`
	AfterPath   string  `json:"after_path"`
	BeforeLabel string  `json:"before_label"`
	AfterLabel  string  `json:"after_label"`
	DiffRatio   float64 `json:"diff_ratio"`
	DiffPixels  int     `json:"diff_pixels"`
	TotalPixels int     `json:"total_pixels"`
}

type ROICropSpec struct {
	Path    string  `json:"path"`
	Caption string  `json:"caption,omitempty"`
	Badge   string  `json:"badge,omitempty"`
	Tone    string  `json:"tone,omitempty"`
	XFrac   float64 `json:"x_frac"`
	YFrac   float64 `json:"y_frac"`
	WFrac   float64 `json:"w_frac"`
	HFrac   float64 `json:"h_frac"`
}

type ROISpecDoc struct {
	Title    string        `json:"title,omitempty"`
	Subtitle string        `json:"subtitle,omitempty"`
	Cols     int           `json:"cols,omitempty"`
	Width    int           `json:"width,omitempty"`
	Scale    int           `json:"scale,omitempty"`
	Crops    []ROICropSpec `json:"crops"`
}

type ROICropResult struct {
	SrcPath    string `json:"src_path"`
	Caption    string `json:"caption"`
	Badge      string `json:"badge,omitempty"`
	Tone       string `json:"tone,omitempty"`
	CropRect   [4]int `json:"crop_rect"`
	Label      string `json:"label"`
	SourceSize [2]int `json:"source_size"`
}

type GridCellSpec struct {
	Caption string `json:"caption"`
	Path    string `json:"path"`
	Badge   string `json:"badge,omitempty"`
	Tone    string `json:"tone,omitempty"`
}

type GridSpecDoc struct {
	Title    string         `json:"title,omitempty"`
	Subtitle string         `json:"subtitle,omitempty"`
	Cols     int            `json:"cols,omitempty"`
	Width    int            `json:"width,omitempty"`
	Scale    int            `json:"scale,omitempty"`
	Cells    []GridCellSpec `json:"cells"`
}

type InspectPNGOutput struct {
	OK      bool               `json:"ok"`
	MinStd  float64            `json:"min_std"`
	MinP99  float64            `json:"min_p99"`
	Results []ScreenshotMetric `json:"results"`
}

type SheetOutput struct {
	OK       bool                `json:"ok"`
	OutPath  string              `json:"out_path"`
	Width    int                 `json:"width"`
	Height   int                 `json:"height"`
	Scale    int                 `json:"scale"`
	Renderer string              `json:"renderer"`
	Items    int                 `json:"items"`
	Pairs    []ComparePairResult `json:"pairs,omitempty"`
	Crops    []ROICropResult     `json:"crops,omitempty"`
}

type BackdropCaptureOutput struct {
	OK               bool              `json:"ok"`
	Supported        bool              `json:"supported"`
	OutPath          string            `json:"out_path,omitempty"`
	HWND             uint64            `json:"hwnd,omitempty"`
	PID              uint32            `json:"pid,omitempty"`
	WindowClass      string            `json:"window_class,omitempty"`
	Bounds           [4]int            `json:"bounds,omitempty"`
	NonBackdropRatio float64           `json:"non_backdrop_ratio,omitempty"`
	Metrics          *ScreenshotMetric `json:"metrics,omitempty"`
	Error            string            `json:"error,omitempty"`
}

type renderTile struct {
	ImagePath string
	Caption   string
	Meta      string
	Badge     string
	Tone      string
	ImgW      int
	ImgH      int
}

type renderSheetRequest struct {
	Title    string
	Subtitle string
	Cols     int
	Width    int
	Scale    int
	OutPath  string
	Browser  string
	NoBrowse bool
	Compare  []renderCompareRow
	Tiles    []renderTile
}

type renderCompareRow struct {
	Caption     string
	Meta        string
	BeforeLabel string
	AfterLabel  string
	BeforePath  string
	AfterPath   string
	BeforeW     int
	BeforeH     int
	AfterW      int
	AfterH      int
}

func validateStandaloneMode(o options) (string, error) {
	var modes []string
	if o.checkFeatures {
		modes = append(modes, "--check-features")
	}
	if strings.TrimSpace(o.inspectPNGArg) != "" {
		modes = append(modes, "--inspect-png")
	}
	if strings.TrimSpace(o.comparePNGArg) != "" {
		modes = append(modes, "--compare-png")
	}
	if strings.TrimSpace(o.compareSpec) != "" {
		modes = append(modes, "--compare-spec")
	}
	if strings.TrimSpace(o.roiCropArg) != "" {
		modes = append(modes, "--roi-crop")
	}
	if strings.TrimSpace(o.roiSpec) != "" {
		modes = append(modes, "--roi-spec")
	}
	if strings.TrimSpace(o.gridSpec) != "" {
		modes = append(modes, "--grid-spec")
	}
	if o.backdropCapture {
		modes = append(modes, "--backdrop-capture")
	}
	if len(modes) == 0 {
		return "", nil
	}
	if len(modes) > 1 {
		return "", fmt.Errorf("conflicting standalone mode flags: %s (specify at most one)", strings.Join(modes, ", "))
	}
	mode := modes[0]
	if o.minStd < 0 || o.minP99 < 0 || math.IsNaN(o.minStd) || math.IsNaN(o.minP99) {
		return "", errors.New("--min-std and --min-p99 must be non-negative finite numbers")
	}
	if o.cols < 0 || o.width < 0 || o.scale < 0 {
		return "", errors.New("--cols, --width, and --scale must be >= 0")
	}
	if o.pad < 0 {
		return "", errors.New("--pad must be >= 0")
	}
	switch mode {
	case "--compare-png", "--compare-spec", "--roi-crop", "--roi-spec", "--grid-spec":
		if strings.TrimSpace(o.outPath) == "" {
			return "", fmt.Errorf("%s requires --out <png>", mode)
		}
	case "--backdrop-capture":
		if strings.TrimSpace(o.outPath) == "" {
			return "", errors.New("--backdrop-capture requires --out <png>")
		}
		if o.targetPID <= 0 && strings.TrimSpace(o.windowClass) == "" {
			return "", errors.New("--backdrop-capture requires --pid <int> or --window-class <string>")
		}
		if _, err := parseHexColor(o.bgHex); err != nil {
			return "", fmt.Errorf("invalid --bg %q: %w", o.bgHex, err)
		}
	}
	if o.tone != "" {
		switch strings.ToLower(strings.TrimSpace(o.tone)) {
		case "bad", "good", "info":
		default:
			return "", fmt.Errorf("invalid --tone %q (want bad|good|info)", o.tone)
		}
	}
	return mode, nil
}

func maybeRunStandaloneVisualTool(o options) (bool, error) {
	switch {
	case strings.TrimSpace(o.inspectPNGArg) != "":
		return true, runInspectPNGMode(o)
	case strings.TrimSpace(o.comparePNGArg) != "":
		return true, runComparePNGMode(o)
	case strings.TrimSpace(o.compareSpec) != "":
		return true, runCompareSpecMode(o)
	case strings.TrimSpace(o.roiCropArg) != "":
		return true, runROICropMode(o)
	case strings.TrimSpace(o.roiSpec) != "":
		return true, runROISpecMode(o)
	case strings.TrimSpace(o.gridSpec) != "":
		return true, runGridSpecMode(o)
	case o.backdropCapture:
		return true, runBackdropCaptureMode(o)
	default:
		return false, nil
	}
}

func emitJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func parseHexColor(s string) (color.RGBA, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 6 {
		return color.RGBA{}, errors.New("expected 6-digit hex RRGGBB")
	}
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 3 {
		return color.RGBA{}, errors.New("expected 6-digit hex RRGGBB")
	}
	return color.RGBA{R: b[0], G: b[1], B: b[2], A: 255}, nil
}

func resolveSpecPath(baseDir, p string) string {
	t := strings.TrimSpace(p)
	if t == "" || filepath.IsAbs(t) {
		return t
	}
	return filepath.Join(baseDir, t)
}

func runInspectPNGMode(o options) error {
	var paths []string
	for _, part := range strings.Split(o.inspectPNGArg, ",") {
		if p := strings.TrimSpace(part); p != "" {
			paths = append(paths, p)
		}
	}
	for _, extra := range o.inspectExtra {
		if p := strings.TrimSpace(extra); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return errors.New("--inspect-png requires at least one PNG path")
	}
	out := InspectPNGOutput{
		OK:      true,
		MinStd:  o.minStd,
		MinP99:  o.minP99,
		Results: make([]ScreenshotMetric, 0, len(paths)),
	}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		m := inspectPNGWithThresholds(filepath.Base(abs), abs, o.minStd, o.minP99)
		out.Results = append(out.Results, m)
		if m.Error != "" || m.Blank || m.Blurry {
			out.OK = false
		}
	}
	if err := emitJSON(out); err != nil {
		return err
	}
	if !out.OK {
		return errors.New("inspect-png failed: one or more PNGs failed quality check")
	}
	return nil
}

func runComparePNGMode(o options) error {
	parts := strings.Split(o.comparePNGArg, ",")
	if len(parts) != 2 {
		return fmt.Errorf("--compare-png expects <before.png,after.png>, got %q", o.comparePNGArg)
	}
	before := strings.TrimSpace(parts[0])
	after := strings.TrimSpace(parts[1])
	if before == "" || after == "" {
		return fmt.Errorf("--compare-png requires non-empty before and after paths")
	}
	absBefore, err := filepath.Abs(before)
	if err != nil {
		return err
	}
	absAfter, err := filepath.Abs(after)
	if err != nil {
		return err
	}
	bLbl := strings.TrimSpace(o.beforeLabel)
	if bLbl == "" {
		bLbl = "Before"
	}
	aLbl := strings.TrimSpace(o.afterLabel)
	if aLbl == "" {
		aLbl = "After"
	}
	capText := strings.TrimSpace(o.caption)
	if capText == "" {
		capText = filepath.Base(absBefore) + " vs " + filepath.Base(absAfter)
	}
	title := strings.TrimSpace(o.title)
	if title == "" {
		title = "Before / After Comparison"
	}
	return executeCompareRows(o, CompareSpecDoc{
		Title: title,
		Width: o.width,
		Scale: o.scale,
		Rows: []CompareRowSpec{{
			Caption:     capText,
			BeforePath:  absBefore,
			AfterPath:   absAfter,
			BeforeLabel: bLbl,
			AfterLabel:  aLbl,
		}},
	})
}

func runCompareSpecMode(o options) error {
	absSpec, err := filepath.Abs(o.compareSpec)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(absSpec)
	if err != nil {
		return err
	}
	baseDir := filepath.Dir(absSpec)
	var doc CompareSpecDoc
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Rows) == 0 {
		var rows []CompareRowSpec
		if arrErr := json.Unmarshal(raw, &rows); arrErr != nil {
			if err != nil {
				return fmt.Errorf("parse --compare-spec: %w", err)
			}
			return errors.New("--compare-spec contains no rows")
		}
		doc.Rows = rows
	}
	if len(doc.Rows) == 0 {
		return errors.New("--compare-spec contains no rows")
	}
	if strings.TrimSpace(o.title) != "" {
		doc.Title = strings.TrimSpace(o.title)
	}
	if strings.TrimSpace(doc.Title) == "" {
		doc.Title = "Before / After Comparison"
	}
	if o.width > 0 {
		doc.Width = o.width
	}
	if o.scale > 0 {
		doc.Scale = o.scale
	}
	for i := range doc.Rows {
		doc.Rows[i].BeforePath = resolveSpecPath(baseDir, doc.Rows[i].BeforePath)
		doc.Rows[i].AfterPath = resolveSpecPath(baseDir, doc.Rows[i].AfterPath)
		if strings.TrimSpace(o.beforeLabel) != "" && strings.TrimSpace(doc.Rows[i].BeforeLabel) == "" {
			doc.Rows[i].BeforeLabel = strings.TrimSpace(o.beforeLabel)
		}
		if strings.TrimSpace(o.afterLabel) != "" && strings.TrimSpace(doc.Rows[i].AfterLabel) == "" {
			doc.Rows[i].AfterLabel = strings.TrimSpace(o.afterLabel)
		}
		if strings.TrimSpace(doc.Rows[i].BeforeLabel) == "" {
			doc.Rows[i].BeforeLabel = "Before"
		}
		if strings.TrimSpace(doc.Rows[i].AfterLabel) == "" {
			doc.Rows[i].AfterLabel = "After"
		}
	}
	return executeCompareRows(o, doc)
}

func executeCompareRows(o options, doc CompareSpecDoc) error {
	absOut, err := filepath.Abs(o.outPath)
	if err != nil {
		return err
	}
	width := doc.Width
	if width <= 0 {
		width = 1920
	}
	scale := doc.Scale
	if scale <= 0 {
		scale = 2
	}

	pairs := make([]ComparePairResult, 0, len(doc.Rows))
	renderRows := make([]renderCompareRow, 0, len(doc.Rows))
	for _, r := range doc.Rows {
		if r.BeforePath == "" || r.AfterPath == "" {
			return errors.New("compare row requires both before_path and after_path")
		}
		absB, err := filepath.Abs(r.BeforePath)
		if err != nil {
			return err
		}
		absA, err := filepath.Abs(r.AfterPath)
		if err != nil {
			return err
		}
		ratio, diffPx, totalPx, err := pngDiffRatio(absB, absA)
		if err != nil {
			return err
		}
		bCfg, err := readPNGSize(absB)
		if err != nil {
			return err
		}
		aCfg, err := readPNGSize(absA)
		if err != nil {
			return err
		}
		ratioRounded := math.Round(ratio*1_000_000) / 1_000_000
		capText := strings.TrimSpace(r.Caption)
		if capText == "" {
			capText = filepath.Base(absB) + " vs " + filepath.Base(absA)
		}
		meta := fmt.Sprintf("diff: %d / %d px (%.4f%%)", diffPx, totalPx, ratio*100)
		pairs = append(pairs, ComparePairResult{
			Caption:     capText,
			BeforePath:  absB,
			AfterPath:   absA,
			BeforeLabel: r.BeforeLabel,
			AfterLabel:  r.AfterLabel,
			DiffRatio:   ratioRounded,
			DiffPixels:  diffPx,
			TotalPixels: totalPx,
		})
		renderRows = append(renderRows, renderCompareRow{
			Caption:     capText,
			Meta:        meta,
			BeforeLabel: r.BeforeLabel,
			AfterLabel:  r.AfterLabel,
			BeforePath:  absB,
			AfterPath:   absA,
			BeforeW:     bCfg.Width,
			BeforeH:     bCfg.Height,
			AfterW:      aCfg.Width,
			AfterH:      aCfg.Height,
		})
	}

	req := renderSheetRequest{
		Title:    doc.Title,
		Subtitle: doc.Subtitle,
		Cols:     2,
		Width:    width,
		Scale:    scale,
		OutPath:  absOut,
		Browser:  o.browser,
		NoBrowse: o.noBrowser,
		Compare:  renderRows,
	}
	renderer, outW, outH, actualScale, err := renderVisualSheet(req)
	if err != nil {
		return err
	}
	out := SheetOutput{
		OK:       true,
		OutPath:  absOut,
		Width:    outW,
		Height:   outH,
		Scale:    actualScale,
		Renderer: renderer,
		Items:    len(pairs),
		Pairs:    pairs,
	}
	return emitJSON(out)
}

func parseROICropArg(arg string) (string, float64, float64, float64, float64, error) {
	idx := strings.LastIndex(arg, ":")
	if idx <= 0 || idx == len(arg)-1 {
		return "", 0, 0, 0, 0, fmt.Errorf("--roi-crop expects <src.png:x,y,w,h>, got %q", arg)
	}
	src := strings.TrimSpace(arg[:idx])
	coordStr := strings.TrimSpace(arg[idx+1:])
	parts := strings.Split(coordStr, ",")
	if len(parts) != 4 {
		return "", 0, 0, 0, 0, fmt.Errorf("--roi-crop coordinates must be x,y,w,h, got %q", coordStr)
	}
	vals := make([]float64, 4)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return "", 0, 0, 0, 0, fmt.Errorf("invalid --roi-crop coordinate %q", p)
		}
		vals[i] = v
	}
	if vals[2] <= 0 || vals[3] <= 0 {
		return "", 0, 0, 0, 0, errors.New("--roi-crop width and height fractions must be > 0")
	}
	return src, vals[0], vals[1], vals[2], vals[3], nil
}

func runROICropMode(o options) error {
	src, xf, yf, wf, hf, err := parseROICropArg(o.roiCropArg)
	if err != nil {
		return err
	}
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(o.title)
	if title == "" {
		title = "ROI Crop Zoom Sheet"
	}
	capText := strings.TrimSpace(o.caption)
	if capText == "" {
		capText = filepath.Base(absSrc)
	}
	cols := o.cols
	if cols <= 0 {
		cols = 1
	}
	return executeROICrops(o, ROISpecDoc{
		Title: title,
		Cols:  cols,
		Width: o.width,
		Scale: o.scale,
		Crops: []ROICropSpec{{
			Path:    absSrc,
			Caption: capText,
			Badge:   strings.TrimSpace(o.badge),
			Tone:    strings.ToLower(strings.TrimSpace(o.tone)),
			XFrac:   xf,
			YFrac:   yf,
			WFrac:   wf,
			HFrac:   hf,
		}},
	})
}

func runROISpecMode(o options) error {
	absSpec, err := filepath.Abs(o.roiSpec)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(absSpec)
	if err != nil {
		return err
	}
	baseDir := filepath.Dir(absSpec)
	var doc ROISpecDoc
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Crops) == 0 {
		var crops []ROICropSpec
		if arrErr := json.Unmarshal(raw, &crops); arrErr != nil {
			if err != nil {
				return fmt.Errorf("parse --roi-spec: %w", err)
			}
			return errors.New("--roi-spec contains no crops")
		}
		doc.Crops = crops
	}
	if len(doc.Crops) == 0 {
		return errors.New("--roi-spec contains no crops")
	}
	if strings.TrimSpace(o.title) != "" {
		doc.Title = strings.TrimSpace(o.title)
	}
	if strings.TrimSpace(doc.Title) == "" {
		doc.Title = "ROI Crop Zoom Sheet"
	}
	if o.cols > 0 {
		doc.Cols = o.cols
	}
	if o.width > 0 {
		doc.Width = o.width
	}
	if o.scale > 0 {
		doc.Scale = o.scale
	}
	for i := range doc.Crops {
		doc.Crops[i].Path = resolveSpecPath(baseDir, doc.Crops[i].Path)
		if doc.Crops[i].WFrac <= 0 || doc.Crops[i].HFrac <= 0 {
			return fmt.Errorf("roi crop %d must have w_frac > 0 and h_frac > 0", i)
		}
		tone := strings.ToLower(strings.TrimSpace(doc.Crops[i].Tone))
		switch tone {
		case "", "bad", "good", "info":
			doc.Crops[i].Tone = tone
		default:
			return fmt.Errorf("roi crop %d invalid tone %q (want bad|good|info)", i, doc.Crops[i].Tone)
		}
	}
	return executeROICrops(o, doc)
}

func computeClampedCropRect(sw, sh int, xf, yf, wf, hf float64) (int, int, int, int) {
	clamp01 := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	xf = clamp01(xf)
	yf = clamp01(yf)
	wf = clamp01(wf)
	hf = clamp01(hf)

	minW := 16
	if sw < minW {
		minW = sw
	}
	minH := 16
	if sh < minH {
		minH = sh
	}

	x0 := int(math.Round(xf * float64(sw)))
	y0 := int(math.Round(yf * float64(sh)))
	cw := int(math.Round(wf * float64(sw)))
	ch := int(math.Round(hf * float64(sh)))

	if cw < minW {
		cw = minW
	}
	if ch < minH {
		ch = minH
	}
	if cw > sw {
		cw = sw
	}
	if ch > sh {
		ch = sh
	}
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x0+cw > sw {
		x0 = sw - cw
	}
	if y0+ch > sh {
		y0 = sh - ch
	}
	return x0, y0, cw, ch
}

func executeROICrops(o options, doc ROISpecDoc) error {
	absOut, err := filepath.Abs(o.outPath)
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "agy-roi-crop-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	results := make([]ROICropResult, 0, len(doc.Crops))
	tiles := make([]renderTile, 0, len(doc.Crops))
	for i, c := range doc.Crops {
		absSrc, err := filepath.Abs(c.Path)
		if err != nil {
			return err
		}
		img, _, err := loadPNG(absSrc)
		if err != nil {
			return fmt.Errorf("load roi source %s: %w", absSrc, err)
		}
		b := img.Bounds()
		sw, sh := b.Dx(), b.Dy()
		if sw <= 0 || sh <= 0 {
			return fmt.Errorf("empty roi source %s", absSrc)
		}
		x0, y0, cw, ch := computeClampedCropRect(sw, sh, c.XFrac, c.YFrac, c.WFrac, c.HFrac)
		dst := image.NewRGBA(image.Rect(0, 0, cw, ch))
		draw.Draw(dst, dst.Bounds(), img, image.Pt(b.Min.X+x0, b.Min.Y+y0), draw.Src)

		cropPath := filepath.Join(tmpDir, fmt.Sprintf("crop-%02d.png", i+1))
		if err := writePNG(cropPath, dst); err != nil {
			return err
		}
		label := fmt.Sprintf("crop %d,%d -> %dx%d", x0, y0, cw, ch)
		capText := strings.TrimSpace(c.Caption)
		if capText == "" {
			capText = filepath.Base(absSrc)
		}
		tone := c.Tone
		if c.Badge != "" && tone == "" {
			tone = "info"
		}
		results = append(results, ROICropResult{
			SrcPath:    absSrc,
			Caption:    capText,
			Badge:      c.Badge,
			Tone:       tone,
			CropRect:   [4]int{x0, y0, cw, ch},
			Label:      label,
			SourceSize: [2]int{sw, sh},
		})
		tiles = append(tiles, renderTile{
			ImagePath: cropPath,
			Caption:   capText,
			Meta:      label,
			Badge:     c.Badge,
			Tone:      tone,
			ImgW:      cw,
			ImgH:      ch,
		})
	}

	cols := doc.Cols
	if cols <= 0 {
		if len(tiles) <= 2 {
			cols = len(tiles)
		} else {
			cols = 3
		}
	}
	width := doc.Width
	if width <= 0 {
		width = 1920
	}
	scale := doc.Scale
	if scale <= 0 {
		scale = 2
	}
	renderer, outW, outH, actualScale, err := renderVisualSheet(renderSheetRequest{
		Title:    doc.Title,
		Subtitle: doc.Subtitle,
		Cols:     cols,
		Width:    width,
		Scale:    scale,
		OutPath:  absOut,
		Browser:  o.browser,
		NoBrowse: o.noBrowser,
		Tiles:    tiles,
	})
	if err != nil {
		return err
	}
	return emitJSON(SheetOutput{
		OK:       true,
		OutPath:  absOut,
		Width:    outW,
		Height:   outH,
		Scale:    actualScale,
		Renderer: renderer,
		Items:    len(results),
		Crops:    results,
	})
}

func runGridSpecMode(o options) error {
	absSpec, err := filepath.Abs(o.gridSpec)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(absSpec)
	if err != nil {
		return err
	}
	baseDir := filepath.Dir(absSpec)
	var doc GridSpecDoc
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cells) == 0 {
		var cells []GridCellSpec
		if arrErr := json.Unmarshal(raw, &cells); arrErr != nil {
			if err != nil {
				return fmt.Errorf("parse --grid-spec: %w", err)
			}
			return errors.New("--grid-spec contains no cells")
		}
		doc.Cells = cells
	}
	if len(doc.Cells) == 0 {
		return errors.New("--grid-spec contains no cells")
	}
	if strings.TrimSpace(o.title) != "" {
		doc.Title = strings.TrimSpace(o.title)
	}
	if strings.TrimSpace(doc.Title) == "" {
		doc.Title = "Contact Sheet"
	}
	if o.cols > 0 {
		doc.Cols = o.cols
	}
	if doc.Cols <= 0 {
		if len(doc.Cells) <= 2 {
			doc.Cols = len(doc.Cells)
		} else {
			doc.Cols = 3
		}
	}
	if o.width > 0 {
		doc.Width = o.width
	}
	if doc.Width <= 0 {
		doc.Width = 1920
	}
	if o.scale > 0 {
		doc.Scale = o.scale
	}
	if doc.Scale <= 0 {
		doc.Scale = 2
	}

	for i := range doc.Cells {
		tone := strings.ToLower(strings.TrimSpace(doc.Cells[i].Tone))
		switch tone {
		case "", "bad", "good", "info":
			doc.Cells[i].Tone = tone
		default:
			return fmt.Errorf("grid cell %d invalid tone %q (want bad|good|info)", i, doc.Cells[i].Tone)
		}
	}

	tiles := make([]renderTile, 0, len(doc.Cells))
	for i, c := range doc.Cells {
		p := resolveSpecPath(baseDir, c.Path)
		absP, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		cfg, err := readPNGSize(absP)
		if err != nil {
			return fmt.Errorf("grid cell %d (%s): %w", i, absP, err)
		}
		capText := strings.TrimSpace(c.Caption)
		if capText == "" {
			capText = filepath.Base(absP)
		}
		tone := c.Tone
		if c.Badge != "" && tone == "" {
			tone = "info"
		}
		tiles = append(tiles, renderTile{
			ImagePath: absP,
			Caption:   capText,
			Meta:      fmt.Sprintf("%dx%d", cfg.Width, cfg.Height),
			Badge:     c.Badge,
			Tone:      tone,
			ImgW:      cfg.Width,
			ImgH:      cfg.Height,
		})
	}

	absOut, err := filepath.Abs(o.outPath)
	if err != nil {
		return err
	}
	renderer, outW, outH, actualScale, err := renderVisualSheet(renderSheetRequest{
		Title:    doc.Title,
		Subtitle: doc.Subtitle,
		Cols:     doc.Cols,
		Width:    doc.Width,
		Scale:    doc.Scale,
		OutPath:  absOut,
		Browser:  o.browser,
		NoBrowse: o.noBrowser,
		Tiles:    tiles,
	})
	if err != nil {
		return err
	}
	return emitJSON(SheetOutput{
		OK:       true,
		OutPath:  absOut,
		Width:    outW,
		Height:   outH,
		Scale:    actualScale,
		Renderer: renderer,
		Items:    len(tiles),
	})
}

func readPNGSize(path string) (image.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return image.Config{}, err
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		return image.Config{}, fmt.Errorf("decode PNG config %s: %w", path, err)
	}
	return cfg, nil
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func calcNonBackdropRatio(path string, bg color.RGBA) (float64, error) {
	img, _, err := loadPNG(path)
	if err != nil {
		return 0, err
	}
	b := img.Bounds()
	total := b.Dx() * b.Dy()
	if total <= 0 {
		return 0, errors.New("empty image bounds")
	}
	nonBG := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			dr := absDiffU8(r, uint32(bg.R)<<8)
			dg := absDiffU8(g, uint32(bg.G)<<8)
			db := absDiffU8(bl, uint32(bg.B)<<8)
			if dr+dg+db > 70 {
				nonBG++
			}
		}
	}
	return math.Round((float64(nonBG)/float64(total))*1_000_000) / 1_000_000, nil
}

func pathToFileURL(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	sl := filepath.ToSlash(abs)
	if !strings.HasPrefix(sl, "/") {
		sl = "/" + sl
	}
	return (&url.URL{Scheme: "file", Path: sl}).String()
}

func estimateSheetHeight(req renderSheetRequest) int {
	const (
		pad             = 28
		headerH         = 66
		subH            = 28
		gap             = 18
		cardChromeTile  = 90
		cardChromePair  = 110
		cardHorizChrome = 44
		pairCardHoriz   = 30
		pairBoxHoriz    = 14
		colGap          = 14
		maxTileH        = 540
		minTileH        = 180
		maxPairH        = 640
		minPairH        = 180
		extraSafe       = 48
	)
	hdrBlock := headerH
	if strings.TrimSpace(req.Subtitle) != "" {
		hdrBlock += subH
	}
	innerW := req.Width - pad*2
	if len(req.Compare) > 0 {
		colW := (innerW-pairCardHoriz-colGap)/2 - pairBoxHoriz
		if colW < 1 {
			colW = 1
		}
		h := pad*2 + hdrBlock + gap
		for i, r := range req.Compare {
			if i > 0 {
				h += gap
			}
			imgH := func(iw, ih int) int {
				if iw <= 0 || ih <= 0 {
					return minPairH
				}
				sh := int(math.Ceil(float64(colW) * float64(ih) / float64(iw)))
				if sh > maxPairH {
					return maxPairH
				}
				if sh < minPairH {
					return minPairH
				}
				return sh
			}
			bh := imgH(r.BeforeW, r.BeforeH)
			ah := imgH(r.AfterW, r.AfterH)
			rowImgH := bh
			if ah > rowImgH {
				rowImgH = ah
			}
			h += cardChromePair + rowImgH
		}
		return h + extraSafe
	}

	cols := req.Cols
	if cols <= 0 {
		cols = 1
	}
	cellW := (innerW-(cols-1)*gap)/cols - cardHorizChrome
	if cellW < 1 {
		cellW = 1
	}
	h := pad*2 + hdrBlock
	rows := (len(req.Tiles) + cols - 1) / cols
	if rows > 0 {
		h += gap
	}
	for r := 0; r < rows; r++ {
		if r > 0 {
			h += gap
		}
		rowMax := minTileH
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			if idx >= len(req.Tiles) {
				break
			}
			t := req.Tiles[idx]
			th := minTileH
			if t.ImgW > 0 && t.ImgH > 0 {
				scale := float64(cellW) / float64(t.ImgW)
				th = int(math.Ceil(float64(t.ImgH) * scale))
				if th > maxTileH {
					th = maxTileH
				}
				if th < minTileH {
					th = minTileH
				}
			}
			if th > rowMax {
				rowMax = th
			}
		}
		h += cardChromeTile + rowMax
	}
	return h + extraSafe
}

func buildSheetHTML(req renderSheetRequest, height int) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><style>`)
	b.WriteString(`@media (prefers-reduced-motion: reduce){*{animation:none!important;transition:none!important}}`)
	fmt.Fprintf(&b, `*{box-sizing:border-box}html,body{margin:0;padding:0;width:%dpx;min-height:%dpx;background:#0f1117;color:#e6eaf2;font-family:'Source Han Sans CN','Segoe UI',system-ui,sans-serif;-webkit-font-smoothing:antialiased}`, req.Width, height)
	b.WriteString(`.wrap{padding:28px;display:flex;flex-direction:column;gap:18px}`)
	b.WriteString(`.hdr{display:flex;flex-direction:column;gap:4px;border-bottom:1px solid #262c3b;padding-bottom:14px}`)
	b.WriteString(`.hdr h1{margin:0;font-size:22px;font-weight:600;letter-spacing:.2px;color:#f3f6fb}`)
	b.WriteString(`.hdr p{margin:0;font-size:13px;color:#9aa4b8}`)
	b.WriteString(`.card{background:#171a23;border:1px solid #2a3040;border-radius:10px;padding:12px 14px 14px;display:flex;flex-direction:column;gap:10px}`)
	b.WriteString(`.card-head{display:flex;align-items:center;justify-content:space-between;gap:10px;min-height:24px}`)
	b.WriteString(`.card-title{font-size:13px;font-weight:600;color:#e8edf5;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}`)
	b.WriteString(`.meta{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:11px;color:#9aa4b8;white-space:nowrap}`)
	b.WriteString(`.badge{font-size:11px;font-weight:600;padding:2px 8px;border-radius:999px;text-transform:uppercase;letter-spacing:.4px;white-space:nowrap}`)
	b.WriteString(`.badge-bad{background:#4c1d24;color:#fda4af;border:1px solid #be123c}`)
	b.WriteString(`.badge-good{background:#143825;color:#86efac;border:1px solid #15803d}`)
	b.WriteString(`.badge-info{background:#172b4d;color:#93c5fd;border:1px solid #2563eb}`)
	b.WriteString(`.pair-grid{display:grid;grid-template-columns:1fr 1fr;gap:14px}`)
	b.WriteString(`.pane{display:flex;flex-direction:column;gap:6px;min-width:0}`)
	b.WriteString(`.pane-label{font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:.5px;color:#b4bdd0}`)
	b.WriteString(`.img-box{background:#0b0d12;border:1px solid #262c3b;border-radius:6px;display:flex;align-items:center;justify-content:center;padding:6px;overflow:hidden}`)
	b.WriteString(`.img-box img{display:block;max-width:100%;max-height:640px;width:auto;height:auto;object-fit:contain;image-rendering:-webkit-optimize-contrast}`)
	b.WriteString(`.tile-box{background:#0b0d12;border:1px solid #262c3b;border-radius:6px;display:flex;align-items:center;justify-content:center;padding:6px;overflow:hidden;min-height:180px}`)
	b.WriteString(`.tile-box img{display:block;width:100%;max-height:540px;height:auto;object-fit:contain;image-rendering:-webkit-optimize-contrast}`)
	fmt.Fprintf(&b, `.tiles{display:grid;grid-template-columns:repeat(%d,minmax(0,1fr));gap:18px}`, req.Cols)
	b.WriteString(`.head-right{display:flex;align-items:center;gap:8px;flex-shrink:0}`)
	b.WriteString(`</style></head><body><div class="wrap">`)
	b.WriteString(`<div class="hdr"><h1>` + html.EscapeString(req.Title) + `</h1>`)
	if strings.TrimSpace(req.Subtitle) != "" {
		b.WriteString(`<p>` + html.EscapeString(req.Subtitle) + `</p>`)
	}
	b.WriteString(`</div>`)

	if len(req.Compare) > 0 {
		for _, r := range req.Compare {
			b.WriteString(`<div class="card"><div class="card-head"><div class="card-title">` + html.EscapeString(r.Caption) + `</div><div class="meta">` + html.EscapeString(r.Meta) + `</div></div>`)
			b.WriteString(`<div class="pair-grid">`)
			b.WriteString(`<div class="pane"><div class="pane-label">` + html.EscapeString(r.BeforeLabel) + `</div><div class="img-box"><img src="` + html.EscapeString(pathToFileURL(r.BeforePath)) + `"></div></div>`)
			b.WriteString(`<div class="pane"><div class="pane-label">` + html.EscapeString(r.AfterLabel) + `</div><div class="img-box"><img src="` + html.EscapeString(pathToFileURL(r.AfterPath)) + `"></div></div>`)
			b.WriteString(`</div></div>`)
		}
	} else {
		b.WriteString(`<div class="tiles">`)
		for _, t := range req.Tiles {
			b.WriteString(`<div class="card"><div class="card-head"><div class="card-title">` + html.EscapeString(t.Caption) + `</div><div class="head-right">`)
			if t.Badge != "" {
				tone := t.Tone
				if tone == "" {
					tone = "info"
				}
				b.WriteString(`<span class="badge badge-` + html.EscapeString(tone) + `">` + html.EscapeString(t.Badge) + `</span>`)
			}
			b.WriteString(`<span class="meta">` + html.EscapeString(t.Meta) + `</span></div></div>`)
			b.WriteString(`<div class="tile-box"><img src="` + html.EscapeString(pathToFileURL(t.ImagePath)) + `"></div></div>`)
		}
		b.WriteString(`</div>`)
	}

	b.WriteString(`</div></body></html>`)
	return b.String()
}

func renderVisualSheet(req renderSheetRequest) (renderer string, outW int, outH int, actualScale int, err error) {
	if err := os.MkdirAll(filepath.Dir(req.OutPath), 0o755); err != nil {
		return "", 0, 0, 0, err
	}
	if !req.NoBrowse {
		if browserBin, bErr := findSystemBrowser(req.Browser); bErr == nil {
			estH := estimateSheetHeight(req)
			if rErr := renderSheetWithBrowser(browserBin, req, estH); rErr == nil {
				m := inspectPNG(filepath.Base(req.OutPath), req.OutPath)
				if m.Error == "" && !m.Blank {
					return fmt.Sprintf("browser-%dx", req.Scale), m.Width, m.Height, req.Scale, nil
				}
			}
		}
	}
	if err := renderSheetFallbackGo(req); err != nil {
		return "", 0, 0, 0, err
	}
	m := inspectPNG(filepath.Base(req.OutPath), req.OutPath)
	if m.Error != "" {
		return "", 0, 0, 0, fmt.Errorf("fallback sheet inspect failed: %s", m.Error)
	}
	return "go-fallback", m.Width, m.Height, 1, nil
}

func renderSheetWithBrowser(browserBin string, req renderSheetRequest, height int) error {
	tmpDir, err := os.MkdirTemp("", "agy-sheet-browser-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	htmlPath := filepath.Join(tmpDir, "sheet.html")
	if err := os.WriteFile(htmlPath, []byte(buildSheetHTML(req, height)), 0o644); err != nil {
		return err
	}
	profileDir := filepath.Join(tmpDir, "profile")
	_ = os.MkdirAll(profileDir, 0o755)
	_ = os.Remove(req.OutPath)

	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--hide-scrollbars",
		"--disable-extensions",
		fmt.Sprintf("--force-device-scale-factor=%d", req.Scale),
		fmt.Sprintf("--window-size=%d,%d", req.Width, height),
		"--user-data-dir=" + profileDir,
		"--screenshot=" + req.OutPath,
		pathToFileURL(htmlPath),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browserBin, args...)
	configureHiddenCmd(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("browser screenshot failed: %w (stderr=%q)", err, truncateStr(stderr.String(), 300))
	}
	fi, err := os.Stat(req.OutPath)
	if err != nil || fi.Size() < 128 {
		return fmt.Errorf("browser screenshot did not produce valid PNG at %s", req.OutPath)
	}
	return nil
}

func sanitizeFallbackText(s string) string {
	s = strings.ReplaceAll(s, "->", "-")
	s = strings.ReplaceAll(s, ",", " ")
	s = strings.ReplaceAll(s, "%", " PCT")
	return strings.ToUpper(s)
}

func renderSheetFallbackGo(req renderSheetRequest) error {
	const (
		pad     = 24
		gap     = 20
		titleH  = 46
		headerH = 34
	)
	if len(req.Compare) > 0 {
		const (
			paneW = 860
			paneH = 540
			subH  = 24
		)
		sheetW := pad*2 + 2*paneW + gap
		rowH := headerH + subH + paneH
		sheetH := pad*2 + titleH + len(req.Compare)*rowH + (len(req.Compare)-1)*gap
		canvas := image.NewRGBA(image.Rect(0, 0, sheetW, sheetH))
		draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{15, 17, 23, 255}}, image.Point{}, draw.Src)
		drawText(canvas, pad, pad+10, 2, color.RGBA{235, 238, 245, 255}, sanitizeFallbackText(req.Title))
		for i, r := range req.Compare {
			oy := pad + titleH + i*(rowH+gap)
			fillRect(canvas, pad, oy, sheetW-pad*2, headerH, color.RGBA{23, 26, 35, 255})
			drawBorder(canvas, pad, oy, sheetW-pad*2, rowH, color.RGBA{60, 68, 86, 255})
			hdr := sanitizeFallbackText(r.Caption + "  " + r.Meta)
			drawText(canvas, pad+12, oy+10, 2, color.RGBA{228, 233, 242, 255}, truncateStr(hdr, 120))
			drawText(canvas, pad+12, oy+headerH+5, 2, color.RGBA{176, 186, 204, 255}, sanitizeFallbackText(r.BeforeLabel))
			drawText(canvas, pad+paneW+gap+12, oy+headerH+5, 2, color.RGBA{176, 186, 204, 255}, sanitizeFallbackText(r.AfterLabel))
			if imgB, _, err := loadPNG(r.BeforePath); err == nil {
				fitDraw(canvas, imgB, image.Rect(pad+8, oy+headerH+subH+8, pad+paneW-8, oy+rowH-8))
			}
			if imgA, _, err := loadPNG(r.AfterPath); err == nil {
				fitDraw(canvas, imgA, image.Rect(pad+paneW+gap+8, oy+headerH+subH+8, sheetW-pad-8, oy+rowH-8))
			}
		}
		return writePNG(req.OutPath, canvas)
	}

	cols := req.Cols
	if cols <= 0 {
		cols = 1
	}
	cellW := 600
	if cols == 1 {
		cellW = 920
	} else if cols == 2 {
		cellW = 860
	}
	const cellH = 480
	rows := (len(req.Tiles) + cols - 1) / cols
	sheetW := pad*2 + cols*cellW + (cols-1)*gap
	sheetH := pad*2 + titleH + rows*(headerH+cellH) + (rows-1)*gap
	canvas := image.NewRGBA(image.Rect(0, 0, sheetW, sheetH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{15, 17, 23, 255}}, image.Point{}, draw.Src)
	drawText(canvas, pad, pad+10, 2, color.RGBA{235, 238, 245, 255}, sanitizeFallbackText(req.Title))
	for i, t := range req.Tiles {
		c := i % cols
		r := i / cols
		ox := pad + c*(cellW+gap)
		oy := pad + titleH + r*(headerH+cellH+gap)
		fillRect(canvas, ox, oy, cellW, headerH, color.RGBA{23, 26, 35, 255})
		fillRect(canvas, ox, oy+headerH, cellW, cellH, color.RGBA{28, 32, 42, 255})
		drawBorder(canvas, ox, oy, cellW, headerH+cellH, color.RGBA{60, 68, 86, 255})
		lbl := t.Caption
		if t.Badge != "" {
			lbl += " " + t.Badge
		}
		if t.Meta != "" {
			lbl += " " + t.Meta
		}
		maxChars := (cellW - 24) / 12
		drawText(canvas, ox+12, oy+10, 2, color.RGBA{228, 233, 242, 255}, truncateStr(sanitizeFallbackText(lbl), maxChars))
		if img, _, err := loadPNG(t.ImagePath); err == nil {
			fitDraw(canvas, img, image.Rect(ox+8, oy+headerH+8, ox+cellW-8, oy+headerH+cellH-8))
		}
	}
	return writePNG(req.OutPath, canvas)
}
