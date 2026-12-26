package fasttools

import (
	"context"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/utf8cap"
)

var (
	CombineCheckFullOutputForTest          = combineCheckFullOutput
	CombineCheckInlineOutputForTest        = combineCheckInlineOutput
	ArchiveOverflowToStoreWithModeForTest  = archiveOverflowToStoreWithMode
	AppendArchiveFooterWithinBudgetForTest = appendArchiveFooterWithinBudget
)

const OverflowArchiveReserveForTest = overflowArchiveReserve

func FitPartialVerifyResponseForTest(
	ctx context.Context,
	d Deps,
	root pathutil.ConfirmedRoot,
	sessID identity.SessionID,
	receiptText string,
	out sandbox.Output,
	bodyText string,
	budget utf8cap.Budget,
) string {
	archiveCombined, partial := combineCheckFullOutput(out)
	vo := &applyEditsVerifyOutput{
		section:        bodyText,
		fullArchive:    archiveCombined,
		rawCombined:    archiveCombined,
		truncated:      true,
		partialArchive: partial,
	}
	return fitApplyEditsResponse(ctx, d, root, sessID, receiptText, []string{receiptText, bodyText}, vo, nil, budget, true)
}
