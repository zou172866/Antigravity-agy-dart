package main

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSharpPNG(t *testing.T, path string, w, h int, variant int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if ((x/12)+(y/12)+variant)%2 == 0 {
				img.SetRGBA(x, y, color.RGBA{22, 26, 36, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{220, 226, 240, 255})
			}
			if variant == 2 && x > w/3 && x < 2*w/3 && y > h/3 && y < 2*h/3 {
				img.SetRGBA(x, y, color.RGBA{235, 80, 96, 255})
			}
		}
	}
	if err := writePNG(path, img); err != nil {
		t.Fatalf("write sharp PNG: %v", err)
	}
}

func makeSolidPNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	if err := writePNG(path, img); err != nil {
		t.Fatalf("write solid PNG: %v", err)
	}
}

func makeSmoothGradientPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x * 200) / w)
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	if err := writePNG(path, img); err != nil {
		t.Fatalf("write gradient PNG: %v", err)
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = orig

	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, rErr := r.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if rErr != nil {
			break
		}
	}
	_ = r.Close()
	return string(buf), runErr
}

func TestInspectPNGMode(t *testing.T) {
	dir := t.TempDir()
	sharp := filepath.Join(dir, "sharp.png")
	blank := filepath.Join(dir, "blank.png")
	blurry := filepath.Join(dir, "blurry.png")
	missing := filepath.Join(dir, "missing.png")

	makeSharpPNG(t, sharp, 128, 96, 1)
	makeSolidPNG(t, blank, 128, 96, color.RGBA{128, 128, 128, 255})
	makeSmoothGradientPNG(t, blurry, 256, 96)

	out, err := captureStdout(t, func() error {
		return runInspectPNGMode(options{inspectPNGArg: sharp, minStd: 1.5, minP99: 8.0})
	})
	if err != nil {
		t.Fatalf("expected sharp PNG to pass, got err=%v out=%s", err, out)
	}
	var parsed InspectPNGOutput
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if !parsed.OK || len(parsed.Results) != 1 || parsed.Results[0].Blank || parsed.Results[0].Blurry {
		t.Fatalf("unexpected sharp result: %+v", parsed)
	}

	out, err = captureStdout(t, func() error {
		return runInspectPNGMode(options{inspectPNGArg: blank, minStd: 1.5, minP99: 8.0})
	})
	if err == nil {
		t.Fatalf("expected blank PNG to fail, out=%s", out)
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if parsed.OK || !parsed.Results[0].Blank {
		t.Fatalf("expected blank=true, got %+v", parsed.Results[0])
	}

	out, err = captureStdout(t, func() error {
		return runInspectPNGMode(options{inspectPNGArg: blurry, minStd: 1.5, minP99: 8.0})
	})
	if err == nil {
		t.Fatalf("expected blurry PNG to fail, out=%s", out)
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if parsed.OK || !parsed.Results[0].Blurry || parsed.Results[0].Blank {
		t.Fatalf("expected blurry=true blank=false, got %+v", parsed.Results[0])
	}

	out, err = captureStdout(t, func() error {
		return runInspectPNGMode(options{inspectPNGArg: sharp, inspectExtra: []string{missing}, minStd: 1.5, minP99: 8.0})
	})
	if err == nil {
		t.Fatalf("expected missing PNG to fail, out=%s", out)
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if parsed.OK || len(parsed.Results) != 2 || parsed.Results[1].Error == "" {
		t.Fatalf("expected decode error on missing PNG, got %+v", parsed)
	}
}

func TestComparePNGAndSpecFallback(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.png")
	b := filepath.Join(dir, "b.png")
	makeSharpPNG(t, a, 160, 120, 1)
	makeSharpPNG(t, b, 160, 120, 2)

	sameOut := filepath.Join(dir, "same.png")
	raw, err := captureStdout(t, func() error {
		return runComparePNGMode(options{
			comparePNGArg: a + "," + a,
			outPath:       sameOut,
			noBrowser:     true,
		})
	})
	if err != nil {
		t.Fatalf("compare identical failed: %v\n%s", err, raw)
	}
	var res SheetOutput
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || res.Renderer != "go-fallback" || len(res.Pairs) != 1 || res.Pairs[0].DiffPixels != 0 {
		t.Fatalf("unexpected identical compare output: %+v", res)
	}
	if m := inspectPNG("same", sameOut); m.Error != "" || m.Blank {
		t.Fatalf("output PNG invalid: %+v", m)
	}

	diffOut := filepath.Join(dir, "diff.png")
	raw, err = captureStdout(t, func() error {
		return runComparePNGMode(options{
			comparePNGArg: a + "," + b,
			outPath:       diffOut,
			noBrowser:     true,
			title:         "Diff test",
		})
	})
	if err != nil {
		t.Fatalf("compare diff failed: %v\n%s", err, raw)
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || res.Pairs[0].DiffPixels == 0 || res.Pairs[0].DiffRatio <= 0 {
		t.Fatalf("expected non-zero diff, got %+v", res.Pairs[0])
	}

	specPath := filepath.Join(dir, "compare-spec.json")
	specJSON := `[{"caption":"Pair 1","before_path":"a.png","after_path":"b.png","before_label":"Old","after_label":"New"}]`
	if err := os.WriteFile(specPath, []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	specOut := filepath.Join(dir, "spec-compare.png")
	raw, err = captureStdout(t, func() error {
		return runCompareSpecMode(options{compareSpec: specPath, outPath: specOut, noBrowser: true})
	})
	if err != nil {
		t.Fatalf("compare-spec failed: %v\n%s", err, raw)
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || res.Items != 1 || res.Renderer != "go-fallback" {
		t.Fatalf("unexpected compare-spec result: %+v", res)
	}
	if m := inspectPNG("spec-compare", specOut); m.Error != "" || m.Blank {
		t.Fatalf("spec compare PNG invalid: %+v", m)
	}
}

func TestROICropAndSpecFallback(t *testing.T) {
	x0, y0, cw, ch := computeClampedCropRect(200, 100, 0.95, 0.95, 0.01, 0.01)
	if cw != 16 || ch != 16 || x0 != 184 || y0 != 84 {
		t.Fatalf("unexpected clamped tiny rect: %d,%d %dx%d", x0, y0, cw, ch)
	}
	x0, y0, cw, ch = computeClampedCropRect(10, 8, -0.5, -0.5, 0.5, 0.5)
	if x0 != 0 || y0 != 0 || cw != 10 || ch != 8 {
		t.Fatalf("unexpected tiny-source rect: %d,%d %dx%d", x0, y0, cw, ch)
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.png")
	makeSharpPNG(t, src, 240, 160, 2)

	outFile := filepath.Join(dir, "roi.png")
	raw, err := captureStdout(t, func() error {
		return runROICropMode(options{
			roiCropArg: src + ":0.2,0.2,0.4,0.4",
			outPath:    outFile,
			caption:    "Center",
			badge:      "bad",
			tone:       "bad",
			noBrowser:  true,
		})
	})
	if err != nil {
		t.Fatalf("roi-crop failed: %v\n%s", err, raw)
	}
	var res SheetOutput
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || len(res.Crops) != 1 || res.Renderer != "go-fallback" {
		t.Fatalf("unexpected roi-crop output: %+v", res)
	}
	if !strings.HasPrefix(res.Crops[0].Label, "crop ") {
		t.Fatalf("unexpected crop label %q", res.Crops[0].Label)
	}
	if m := inspectPNG("roi", outFile); m.Error != "" || m.Blank {
		t.Fatalf("roi PNG invalid: %+v", m)
	}

	specPath := filepath.Join(dir, "roi-spec.json")
	specJSON := `{"title":"ROI Sheet","cols":2,"crops":[{"path":"src.png","caption":"TL","badge":"info","tone":"info","x_frac":0,"y_frac":0,"w_frac":0.02,"h_frac":0.02},{"path":"src.png","caption":"BR","badge":"good","tone":"good","x_frac":0.8,"y_frac":0.8,"w_frac":0.5,"h_frac":0.5}]}`
	if err := os.WriteFile(specPath, []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	specOut := filepath.Join(dir, "roi-spec.png")
	raw, err = captureStdout(t, func() error {
		return runROISpecMode(options{roiSpec: specPath, outPath: specOut, noBrowser: true})
	})
	if err != nil {
		t.Fatalf("roi-spec failed: %v\n%s", err, raw)
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || len(res.Crops) != 2 || res.Crops[0].CropRect[2] != 16 || res.Crops[0].CropRect[3] != 16 {
		t.Fatalf("unexpected roi-spec crops: %+v", res.Crops)
	}
	if m := inspectPNG("roi-spec", specOut); m.Error != "" || m.Blank {
		t.Fatalf("roi-spec PNG invalid: %+v", m)
	}
}

func TestGridSpecArrayAndObjectFallback(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "one.png")
	p2 := filepath.Join(dir, "two.png")
	makeSharpPNG(t, p1, 200, 140, 1)
	makeSharpPNG(t, p2, 200, 140, 2)

	arrSpec := filepath.Join(dir, "grid-arr.json")
	if err := os.WriteFile(arrSpec, []byte(`[{"caption":"One","path":"one.png"},{"caption":"Two","path":"two.png"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	arrOut := filepath.Join(dir, "grid-arr.png")
	raw, err := captureStdout(t, func() error {
		return runGridSpecMode(options{gridSpec: arrSpec, outPath: arrOut, noBrowser: true})
	})
	if err != nil {
		t.Fatalf("grid array failed: %v\n%s", err, raw)
	}
	var res SheetOutput
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || res.Items != 2 || res.Renderer != "go-fallback" {
		t.Fatalf("unexpected grid array result: %+v", res)
	}
	if m := inspectPNG("grid-arr", arrOut); m.Error != "" || m.Blank {
		t.Fatalf("grid array PNG invalid: %+v", m)
	}

	objSpec := filepath.Join(dir, "grid-obj.json")
	if err := os.WriteFile(objSpec, []byte(`{"title":"Themes","subtitle":"2x","cols":2,"cells":[{"caption":"A","path":"one.png","badge":"ok","tone":"good"},{"caption":"B","path":"two.png"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	objOut := filepath.Join(dir, "grid-obj.png")
	raw, err = captureStdout(t, func() error {
		return runGridSpecMode(options{gridSpec: objSpec, outPath: objOut, noBrowser: true})
	})
	if err != nil {
		t.Fatalf("grid obj failed: %v\n%s", err, raw)
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res.OK || res.Items != 2 {
		t.Fatalf("unexpected grid obj result: %+v", res)
	}
	if m := inspectPNG("grid-obj", objOut); m.Error != "" || m.Blank {
		t.Fatalf("grid obj PNG invalid: %+v", m)
	}
}

func TestValidateStandaloneModeConflictsAndMissingFlags(t *testing.T) {
	if _, err := validateStandaloneMode(options{
		inspectPNGArg: "a.png",
		gridSpec:      "g.json",
		outPath:       "o.png",
		minStd:        1.5,
		minP99:        8.0,
		bgHex:         "808080",
	}); err == nil {
		t.Fatal("expected error for conflicting standalone flags")
	}

	for _, tc := range []options{
		{comparePNGArg: "a.png,b.png", minStd: 1.5, minP99: 8.0},
		{compareSpec: "c.json", minStd: 1.5, minP99: 8.0},
		{roiCropArg: "a.png:0,0,0.5,0.5", minStd: 1.5, minP99: 8.0},
		{roiSpec: "r.json", minStd: 1.5, minP99: 8.0},
		{gridSpec: "g.json", minStd: 1.5, minP99: 8.0},
		{backdropCapture: true, targetPID: 123, bgHex: "808080", minStd: 1.5, minP99: 8.0},
		{backdropCapture: true, outPath: "b.png", bgHex: "808080", minStd: 1.5, minP99: 8.0},
		{backdropCapture: true, outPath: "b.png", targetPID: 123, bgHex: "zzzzzz", minStd: 1.5, minP99: 8.0},
	} {
		if _, err := validateStandaloneMode(tc); err == nil {
			t.Fatalf("expected error for invalid standalone options %+v", tc)
		}
	}

	src, x, y, w, h, err := parseROICropArg(`C:\dir\shot.png:0.1,0.2,0.3,0.4`)
	if err != nil || src != `C:\dir\shot.png` || x != 0.1 || y != 0.2 || w != 0.3 || h != 0.4 {
		t.Fatalf("Windows drive colon parse failed: src=%q coords=%v,%v,%v,%v err=%v", src, x, y, w, h, err)
	}
}

func TestCalcNonBackdropRatio(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bg.png")
	bg := color.RGBA{128, 128, 128, 255}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			if x < 25 {
				img.SetRGBA(x, y, color.RGBA{20, 20, 20, 255})
			} else {
				img.SetRGBA(x, y, bg)
			}
		}
	}
	if err := writePNG(p, img); err != nil {
		t.Fatal(err)
	}
	ratio, err := calcNonBackdropRatio(p, bg)
	if err != nil {
		t.Fatal(err)
	}
	if ratio != 0.25 {
		t.Fatalf("expected 0.25, got %v", ratio)
	}
	_ = png.BestSpeed
}

func TestCheckFeaturesPlaybookAndLeakGuards(t *testing.T) {
	ws := t.TempDir()
	skillDir := filepath.Join(ws, ".agents", "skills", "verify-agy-dart")
	featuresDir := filepath.Join(skillDir, "features")
	scriptsDir := filepath.Join(skillDir, "scripts", "desktope2e")
	if err := os.MkdirAll(featuresDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: verify-agy-dart\ndescription: \"test\"\n---\n\n# Verify\n"), 0o644)
	_ = os.WriteFile(filepath.Join(skillDir, "MAINTAINING.md"), []byte("# Maintain\n"), 0o644)
	_ = os.WriteFile(filepath.Join(featuresDir, "index.md"), []byte("# Index\n\n- [Sample](./sample.md)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(featuresDir, "sample.md"), []byte("# Sample\n\nIntro.\n\n## Sub-features\n\n- a\n\n## How to get to it (user POV)\n\n- b\n\n## Driving it with Go\n\nPreconditions:\n\n- c\n\n## Gotchas\n\n- d\n"), 0o644)
	_ = os.WriteFile(filepath.Join(scriptsDir, "main.go"), []byte("package main\n"), 0o644)

	if err := runCheckFeatures(ws); err == nil {
		t.Fatal("expected error when DESKTOP-PLAYBOOK.md is missing")
	}

	playbookPath := filepath.Join(skillDir, "DESKTOP-PLAYBOOK.md")
	_ = os.WriteFile(playbookPath, []byte("# Playbook\n\nClean content.\n"), 0o644)
	if _, err := captureStdout(t, func() error { return runCheckFeatures(ws) }); err != nil {
		t.Fatalf("expected clean temp workspace to pass check-features, got %v", err)
	}

	_ = os.WriteFile(playbookPath, []byte("# Playbook\n\nBad path C:"+"\\Users\\alice\\file.png\n"), 0o644)
	if err := runCheckFeatures(ws); err == nil {
		t.Fatal("expected error when DESKTOP-PLAYBOOK.md leaks a machine-specific path")
	}

	oversized := strings.Repeat("a", maxSkillFileBytes)
	_ = os.WriteFile(playbookPath, []byte(oversized), 0o644)
	if err := runCheckFeatures(ws); err == nil {
		t.Fatal("expected error when DESKTOP-PLAYBOOK.md exceeds byte cap")
	}
}

func TestEstimateSheetHeightMatchesCSSUpscaleAndMultiRow(t *testing.T) {
	const (
		expectedChromeMin = 28*2 + 66 + 18 + 84 + 48
		maxTileH          = 540
	)
	for _, tc := range []struct {
		name string
		w    int
		h    int
		cols int
	}{
		{"tiny-16x16-1col", 16, 16, 1},
		{"badge-93x49-1col", 93, 49, 1},
		{"playbook-245x123-1col", 245, 123, 1},
		{"wide-491x120-1col", 491, 120, 1},
		{"badge-93x49-2col", 93, 49, 2},
		{"playbook-245x123-2col", 245, 123, 2},
	} {
		req := renderSheetRequest{
			Title: "ROI",
			Cols:  tc.cols,
			Width: 1920,
			Tiles: []renderTile{{ImgW: tc.w, ImgH: tc.h}},
		}
		got := estimateSheetHeight(req)
		cellW := (1920-28*2-(tc.cols-1)*18)/tc.cols - 44
		rawH := int((float64(tc.h) * float64(cellW)) / float64(tc.w))
		if float64(rawH) < (float64(tc.h)*float64(cellW))/float64(tc.w) {
			rawH++
		}
		wantTileH := rawH
		if wantTileH > maxTileH {
			wantTileH = maxTileH
		}
		if wantTileH < 180 {
			wantTileH = 180
		}
		minBudget := expectedChromeMin + wantTileH
		if got < minBudget {
			t.Fatalf("%s: estimateSheetHeight=%d < required minBudget=%d (tileH=%d, cellW=%d)", tc.name, got, minBudget, wantTileH, cellW)
		}
	}

	twoRow := renderSheetRequest{
		Title:    "Two Row ROI",
		Subtitle: "small crops",
		Cols:     1,
		Width:    1920,
		Tiles: []renderTile{
			{ImgW: 93, ImgH: 49},
			{ImgW: 245, ImgH: 123},
		},
	}
	gotTwo := estimateSheetHeight(twoRow)
	minTwo := 28*2 + 66 + 24 + 18 + 2*(84+maxTileH) + 18 + 48
	if gotTwo < minTwo {
		t.Fatalf("two-row ROI height=%d < required minBudget=%d", gotTwo, minTwo)
	}

	twoRowCompare := renderSheetRequest{
		Title:    "Two Row Compare",
		Subtitle: "tall pairs",
		Cols:     2,
		Width:    1920,
		Compare: []renderCompareRow{
			{BeforeW: 900, BeforeH: 700, AfterW: 900, AfterH: 700},
			{BeforeW: 900, BeforeH: 700, AfterW: 900, AfterH: 700},
		},
	}
	gotCmp := estimateSheetHeight(twoRowCompare)
	minCmp := 28*2 + 66 + 24 + 18 + 2*(102+640) + 18 + 48
	if gotCmp < minCmp {
		t.Fatalf("two-row compare height=%d < required minBudget=%d", gotCmp, minCmp)
	}
}

func TestPNGDiffRatioMismatchedDimensions(t *testing.T) {
	dir := t.TempDir()
	shortPath := filepath.Join(dir, "short.png")
	tallPath := filepath.Join(dir, "tall.png")

	shortImg := image.NewRGBA(image.Rect(0, 0, 120, 40))
	tallImg := image.NewRGBA(image.Rect(0, 0, 120, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 120; x++ {
			c := color.RGBA{uint8(x * 2), uint8(y * 2), 180, 255}
			if y < 40 {
				shortImg.SetRGBA(x, y, c)
			}
			tallImg.SetRGBA(x, y, c)
		}
	}
	if err := writePNG(shortPath, shortImg); err != nil {
		t.Fatal(err)
	}
	if err := writePNG(tallPath, tallImg); err != nil {
		t.Fatal(err)
	}

	ratio, diffPx, totalPx, err := pngDiffRatio(shortPath, tallPath)
	if err != nil {
		t.Fatalf("pngDiffRatio failed: %v", err)
	}
	wantTotal := 120 * 100
	wantDiff := 120 * 60
	if totalPx != wantTotal || diffPx != wantDiff || ratio <= 0 {
		t.Fatalf("got ratio=%v diff=%d total=%d; want diff=%d total=%d", ratio, diffPx, totalPx, wantDiff, wantTotal)
	}

	widePath := filepath.Join(dir, "wide.png")
	wideImg := image.NewRGBA(image.Rect(0, 0, 150, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 150; x++ {
			if x < 120 {
				wideImg.SetRGBA(x, y, shortImg.RGBAAt(x, y))
			} else {
				wideImg.SetRGBA(x, y, color.RGBA{10, 200, 30, 255})
			}
		}
	}
	if err := writePNG(widePath, wideImg); err != nil {
		t.Fatal(err)
	}
	ratio2, diffPx2, totalPx2, err := pngDiffRatio(widePath, tallPath)
	if err != nil {
		t.Fatalf("pngDiffRatio wide/tall failed: %v", err)
	}
	wantTotal2 := 150 * 100
	wantDiff2 := wantTotal2 - 120*40
	if totalPx2 != wantTotal2 || diffPx2 != wantDiff2 || ratio2 <= 0 {
		t.Fatalf("wide/tall got ratio=%v diff=%d total=%d; want diff=%d total=%d", ratio2, diffPx2, totalPx2, wantDiff2, wantTotal2)
	}
}

func TestRunGridSpecModeRejectsInvalidTone(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "cell.png")
	makeSharpPNG(t, imgPath, 100, 80, 1)

	specPath := filepath.Join(dir, "bad-tone.json")
	spec := `{"title":"Bad Tone","cells":[{"caption":"Oops","path":"cell.png","badge":"x","tone":"urgent"}]}`
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(dir, "out.png")
	err := runGridSpecMode(options{gridSpec: specPath, outPath: outFile, noBrowser: true})
	if err == nil || !strings.Contains(err.Error(), "invalid tone") {
		t.Fatalf("expected invalid tone error, got %v", err)
	}
}
