package edit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// What has no form is refused before the ledger is asked. A bound of the whole
// request is judged after the renewal and before the operation ID is consumed.
func TestExecuteJudgesItsBoundsOnTheirSideOfTheRenewal(t *testing.T) {
	text := func(old, next string) func(*capability.EditInput) {
		return func(in *capability.EditInput) {
			in.Operation.Edits = []mutation.TextEdit{{OldText: old, NewText: next}}
		}
	}
	edits := func(n int) func(*capability.EditInput) {
		return func(in *capability.EditInput) {
			in.Operation.Edits = slices.Repeat([]mutation.TextEdit{{OldText: "old", NewText: "new"}}, n)
		}
	}
	most := strings.Repeat("x", 256*1024)
	for name, change := range map[string]func(*capability.EditInput){
		"no edits":          edits(0),
		"257 edits":         edits(257),
		"workspace":         func(in *capability.EditInput) { in.WorkspaceID = "" },
		"no path":           func(in *capability.EditInput) { in.Operation.RelativePath = "" },
		"long path":         func(in *capability.EditInput) { in.Operation.RelativePath = strings.Repeat("я", 2049) },
		"hash":              func(in *capability.EditInput) { in.Operation.ExpectedSHA256 = strings.Repeat("A", 64) },
		"nothing to find":   text("", "new"),
		"long old text":     text(most+"x", "new"),
		"long new text":     text("old", most+"x"),
		"fence":             func(in *capability.EditInput) { in.Authority.Fence = "" },
		"store revision":    func(in *capability.EditInput) { in.Authority.StoreRevision = "03" },
		"settings revision": func(in *capability.EditInput) { in.Authority.SettingsRevision = "-1" },
		"generation":        func(in *capability.EditInput) { in.Authority.Generation = "18446744073709551616" },
		"digest":            func(in *capability.EditInput) { in.Authority.ApprovalDigest = "c" },
		"publication":       func(in *capability.EditInput) { in.Authority.PublishOperationID = "" },
	} {
		p, in := &probe{}, input()
		change(&in)
		if out, err := p.service().Execute(context.Background(), selected, in); out != nil || said(err) != invalidCode || len(p.calls) != 0 {
			t.Error(name, out, err, p.calls)
		}
	}
	p := &probe{}
	if _, err := p.service().Execute(context.Background(), capability.EditSelection{}, input()); said(err) != invalidCode || len(p.calls) != 0 {
		t.Error("no operation", err, p.calls)
	}

	renewed := []string{"check", "renew", "bound"}
	for name, change := range map[string]func(*probe, *capability.EditInput){
		"size":              func(p *probe, _ *capability.EditInput) { p.size = 512*1024 - publicationSize(input().Authority) + 1 },
		"unreadable size":   func(p *probe, _ *capability.EditInput) { p.bound = errors.New("cause") },
		"unsafe generation": func(_ *probe, in *capability.EditInput) { in.Authority.Generation = "9007199254740992" },
	} {
		p, in := &probe{}, input()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), selected, in); out != nil || said(err) != invalidCode || !slices.Equal(p.calls, renewed) {
			t.Error(name, out, err, p.calls)
		}
	}

	for name, change := range map[string]func(*probe, *capability.EditInput){
		"256 edits": func(_ *probe, in *capability.EditInput) { edits(256)(in) },
		"text":      func(_ *probe, in *capability.EditInput) { text(most, most[:1])(in) },
		"size":      func(p *probe, _ *capability.EditInput) { p.size = 512*1024 - publicationSize(input().Authority) },
	} {
		p, in := &probe{answer: completed("durable")}, input()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), selected, in); err != nil || out != p.answer {
			t.Error("the largest", name, "is refused", err)
		}
	}
}
