package delivery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// What has no form is refused before the ledger is asked. A bound of the whole
// request is judged after the renewal and before the operation ID is consumed.
func TestExecuteJudgesItsBoundsOnTheirSideOfTheRenewal(t *testing.T) {
	text := func(old, next string) func(*EditInput) {
		return func(in *EditInput) {
			in.Operation.Edits = []mutation.TextEdit{{OldText: old, NewText: next}}
		}
	}
	edits := func(n int) func(*EditInput) {
		return func(in *EditInput) {
			in.Operation.Edits = slices.Repeat([]mutation.TextEdit{{OldText: "old", NewText: "new"}}, n)
		}
	}
	most := strings.Repeat("x", 256*1024)
	for name, change := range map[string]func(*EditInput){
		"no edits":          edits(0),
		"129 edits":         edits(129),
		"workspace":         func(in *EditInput) { in.WorkspaceID = "" },
		"no path":           func(in *EditInput) { in.Operation.RelativePath = "" },
		"long path":         func(in *EditInput) { in.Operation.RelativePath = strings.Repeat("я", 2049) },
		"hash":              func(in *EditInput) { in.Operation.ExpectedSHA256 = strings.Repeat("A", 64) },
		"nothing to find":   text("", "new"),
		"long old text":     text(most+"x", "new"),
		"long new text":     text("old", most+"x"),
		"fence":             func(in *EditInput) { in.Authority.Fence = "" },
		"store revision":    func(in *EditInput) { in.Authority.StoreRevision = "03" },
		"settings revision": func(in *EditInput) { in.Authority.SettingsRevision = "-1" },
		"generation":        func(in *EditInput) { in.Authority.Generation = "18446744073709551616" },
		"digest":            func(in *EditInput) { in.Authority.ApprovalDigest = "c" },
		"publication":       func(in *EditInput) { in.Authority.PublishOperationID = "" },
	} {
		p, in := &editProbe{}, editInput()
		change(&in)
		if out, err := p.service().Execute(context.Background(), editSelected, in); out != nil || editSaid(err) != invalidCode || len(p.calls) != 0 {
			t.Error(name, out, err, p.calls)
		}
	}
	p := &editProbe{}
	if _, err := p.service().Execute(context.Background(), Selection{}, editInput()); editSaid(err) != invalidCode || len(p.calls) != 0 {
		t.Error("no operation", err, p.calls)
	}

	renewed := []string{"check", "renew", "bound"}
	for name, change := range map[string]func(*editProbe, *EditInput){
		"size":              func(p *editProbe, _ *EditInput) { p.size = 512*1024 - publicationSize(editInput().Authority) + 1 },
		"unreadable size":   func(p *editProbe, _ *EditInput) { p.bound = errors.New("cause") },
		"unsafe generation": func(_ *editProbe, in *EditInput) { in.Authority.Generation = "9007199254740992" },
	} {
		p, in := &editProbe{}, editInput()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), editSelected, in); out != nil || editSaid(err) != invalidCode || !slices.Equal(p.calls, renewed) {
			t.Error(name, out, err, p.calls)
		}
	}

	for name, change := range map[string]func(*editProbe, *EditInput){
		"128 edits": func(_ *editProbe, in *EditInput) { edits(128)(in) },
		"text":      func(_ *editProbe, in *EditInput) { text(most, most[:1])(in) },
		"size":      func(p *editProbe, _ *EditInput) { p.size = 512*1024 - publicationSize(editInput().Authority) },
	} {
		p, in := &editProbe{answer: editCompleted("durable")}, editInput()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), editSelected, in); err != nil || out != p.answer {
			t.Error("the largest", name, "is refused", err)
		}
	}
}
