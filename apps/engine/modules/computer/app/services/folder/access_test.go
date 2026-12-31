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
	w.recorded["check"] = connector.Recorded{Status: connector.RecordUnknown, Code: rules.CodeWriteFailed}
	if got := g.CheckGuide(ctx, step); got.Status != "unknown" || w.called("check") != 3 {
		t.Fatal(got, w.calls)
	}
}

func TestGuideCheckFollowsTheApprovalAcrossSetupRevisions(t *testing.T) {
	w, s := opened(t, "ready")
	g := NewGuide(s)
	step := access.Step{Kind: "check", WorkspaceID: folderA, Generation: new(w.doc.Count("computer.generation"))}
	w.doc = w.doc.With("revision", w.doc.Count("revision")+1)
	if got := g.CheckGuide(context.Background(), step); got.Status != "done" {
		t.Fatal(got)
	}
	w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	w.failing["/farol-folders/a"] = context.Canceled
	before := w.doc
	if got := g.CheckGuide(context.Background(), step); got.Status != "refused" || got.Code != rules.CodeRootChanged {
		t.Fatal(got)
	}
	if w.called("inspect") != 1 || w.called("check") != 1 || w.doc != before {
		t.Fatal(w.calls)
	}
}
