package fasttools

import (
	"context"

	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

// CallForCLI invokes a fast tool by canonical name and returns its bounded payload
// alongside a structured CLI exit code (0 on success, 1 on failure) without
// re-parsing rendered Markdown text.
func CallForCLI(ctx context.Context, d Deps, toolName string, rawArgs []byte, budget utf8cap.Budget) (mcp.Payload, int, bool) {
	if d.Cache == nil {
		d.Cache = NewSearchCache()
	}
	if d.Budget <= 0 {
		d.Budget = defaultCallBudget
	}
	if d.Workspace == nil {
		d.Workspace = workspace.NewResolver(d.Config, nil)
	}
	call := mcp.Call{Args: rawArgs}
	var (
		reply  mcp.Reply
		failed bool
	)
	switch toolName {
	case "batch_search":
		reply = runBatchSearch(ctx, d, call)
	case "read_slices":
		reply, failed = runReadSlicesOutcome(ctx, d, call)
	case "apply_edits":
		reply = runApplyEdits(ctx, d, call)
	case "run_checks":
		var allPassed bool
		reply, allPassed = runChecksOutcome(ctx, d, call)
		failed = !allPassed
	default:
		return mcp.Payload{}, 2, false
	}
	if reply == nil {
		reply = mcp.Text("")
	}
	pay := reply.Fit(budget)
	if pay.IsError || failed {
		return pay, 1, true
	}
	return pay, 0, true
}
