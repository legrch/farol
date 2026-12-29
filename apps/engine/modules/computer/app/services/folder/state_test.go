package folder

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestWhatCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderB: rules.CodeUnverified} {
		expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: id})).Outcome, Refused, code)
	}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA, CheckID: "x"})).Outcome, Refused, rules.CodeInput)
	w.doc = nil
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Refused, rules.CodeUnavailable)
}
