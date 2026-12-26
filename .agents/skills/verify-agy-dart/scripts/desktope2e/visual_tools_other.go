//go:build !windows

package main

import "errors"

func runBackdropCaptureMode(_ options) error {
	res := BackdropCaptureOutput{
		OK:        false,
		Supported: false,
		Error:     "--backdrop-capture is only supported on Windows",
	}
	_ = emitJSON(res)
	return errors.New(res.Error)
}
