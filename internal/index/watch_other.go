//go:build !windows

package index

import "agy-dart/internal/pathutil"

type dirWatcher struct{}

func startDirWatcher(_ pathutil.Abs) *dirWatcher {
	return nil
}

func (w *dirWatcher) Drain() ([]string, bool) {
	return nil, true
}

func (w *dirWatcher) Close() {}

func (w *dirWatcher) markOverflow() {}
