//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

func runBackdropCaptureMode(o options) error {
	bg, err := parseHexColor(o.bgHex)
	if err != nil {
		return err
	}
	absOut, err := filepath.Abs(o.outPath)
	if err != nil {
		return err
	}
	wantClass := strings.TrimSpace(o.windowClass)
	var found uintptr
	forEachWindow(func(hwnd uintptr) bool {
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return true
		}
		cls := getWindowClass(hwnd)
		if cls == backdropClassName {
			return true
		}
		pid := getWindowPID(hwnd)
		if o.targetPID > 0 && pid != uint32(o.targetPID) {
			return true
		}
		if wantClass != "" && cls != wantClass {
			return true
		}
		found = hwnd
		return false
	})
	if found == 0 {
		res := BackdropCaptureOutput{
			OK:        false,
			Supported: true,
			Error:     fmt.Sprintf("no visible window matching pid=%d window_class=%q", o.targetPID, wantClass),
		}
		_ = emitJSON(res)
		return fmt.Errorf("%s", res.Error)
	}

	rc, err := captureWithNeutralBackdrop(found, o.pad, bg, absOut)
	if err != nil {
		res := BackdropCaptureOutput{
			OK:          false,
			Supported:   true,
			OutPath:     absOut,
			HWND:        uint64(found),
			PID:         getWindowPID(found),
			WindowClass: getWindowClass(found),
			Error:       err.Error(),
		}
		_ = emitJSON(res)
		return err
	}

	m := inspectPNGWithThresholds(filepath.Base(absOut), absOut, o.minStd, o.minP99)
	ratio, ratioErr := calcNonBackdropRatio(absOut, bg)
	res := BackdropCaptureOutput{
		OK:               true,
		Supported:        true,
		OutPath:          absOut,
		HWND:             uint64(found),
		PID:              getWindowPID(found),
		WindowClass:      getWindowClass(found),
		Bounds:           [4]int{int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom)},
		NonBackdropRatio: ratio,
		Metrics:          &m,
	}
	if ratioErr != nil {
		res.OK = false
		res.Error = ratioErr.Error()
	} else if ratio == 0 {
		res.OK = false
		res.Error = "captured image contains only backdrop pixels (non_backdrop_ratio == 0)"
	} else if m.Error != "" || m.Blank || m.Blurry {
		res.OK = false
		res.Error = fmt.Sprintf("captured PNG failed quality check (blank=%v blurry=%v err=%s)", m.Blank, m.Blurry, m.Error)
	}
	if err := emitJSON(res); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("backdrop-capture failed: %s", res.Error)
	}
	return nil
}
