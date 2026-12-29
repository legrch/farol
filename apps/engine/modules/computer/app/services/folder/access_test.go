package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func TestGuideStopsOnARecordedFailedCheckAndNeverRepeatsAnUnknown(t *testing.T) {
	w, s := opened(t, "ready")
	g := NewGuide(s)
	ctx := context.Background()
	step := access.Step{Kind: "check", WorkspaceID: folderA, CheckID: "00000000-0000-4000-8000-000000000001"}
	if got := g.CheckGuide(ctx, step); got.Status != "done" {
		t.Fatal(got)
	}
	w.failed = &rules.Failure{Code: rules.CodePathRefused}
	if got := g.CheckGuide(ctx, step); got.Status != "failed" || got.Code != rules.CodePathRefused {
		t.Fatal(got)
	}
	w.recorded["check"] = connector.Recorded{Status: Unknown, Code: rules.CodeWriteFailed}
	if got := g.CheckGuide(ctx, step); got.Status != "unknown" || w.called("check") != 3 {
		t.Fatal(got, w.calls)
	}
}
