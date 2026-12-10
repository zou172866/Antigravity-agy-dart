package search

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
)

const defaultGitTimeout = 10 * time.Second

func isGitGrepCommand(safeArgs []string) bool {
	for i, a := range safeArgs {
		if a == "--no-pager" && i+1 < len(safeArgs) {
			return safeArgs[i+1] == "grep"
		}
	}
	return false
}

func RunGit(ctx context.Context, root pathutil.Abs, rawArgs []string, maxResults int) (Result, error) {
	if root == "" {
		return Result{}, fmt.Errorf("git search requires a workspace root")
	}
	safeArgs, err := security.ValidateReadOnlyGitArgs(rawArgs)
	if err != nil {
		return Result{}, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	out, err := proc.Run(ctx, proc.Spec{
		Path: "git",
		Args: safeArgs,
		Dir:  string(root),
	})
	if out.TimedOut {
		return Result{}, fmt.Errorf("git command timed out")
	}
	stdout := out.Stdout.String()
	stderr := strings.TrimSpace(out.Stderr.String())
	if out.ExitCode != 0 {
		// git grep exits 1 with empty stdout/stderr when no matches are found.
		var exitErr *exec.ExitError
		if out.ExitCode == 1 && stderr == "" && stdout == "" && isGitGrepCommand(safeArgs) && (err == nil || errors.As(err, &exitErr)) {
			return Result{Engine: "git"}, nil
		}
		if stderr != "" {
			return Result{}, fmt.Errorf("git exited %d: %s", out.ExitCode, stderr)
		}
		if err != nil {
			return Result{}, err
		}
		return Result{}, fmt.Errorf("git exited %d", out.ExitCode)
	}
	if err != nil {
		return Result{}, err
	}

	limit := clampInt(maxResults, 40, 1, 200)
	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	truncated := false
	if len(lines) > limit*10 {
		lines = lines[:limit*10]
		truncated = true
	}
	return Result{
		Engine:       "git",
		GitOutput:    strings.Join(lines, "\n"),
		TotalMatches: len(lines),
		Truncated:    truncated,
	}, nil
}
