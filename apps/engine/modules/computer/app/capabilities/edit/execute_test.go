package edit

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestExecuteRunsEveryStepInOrderAndStopsAtTheFirstRefusal(t *testing.T) {
	cause := errors.New("cause")
	all := []string{"check", "renew", "bound", "admit op work note.md", "open", "execute", "finish"}
	for _, test := range []struct {
		name    string
		fail    func(*editProbe, *capabilityport.EditInput)
		calls   []string
		said    string
		settled []bool
	}{
		{"complete", func(*editProbe, *capabilityport.EditInput) {}, all, "", []bool{true}},
		{"early refusal", func(p *editProbe, _ *capabilityport.EditInput) { p.early = ledger.Reserved }, all[:1], usedCode, nil},
		{"renewal", func(p *editProbe, _ *capabilityport.EditInput) { p.renew = cause }, all[:2], "cause", nil},
		{"bounds", func(p *editProbe, _ *capabilityport.EditInput) { p.size = 1 << 20 }, all[:3], invalidCode, nil},
		{"claim", func(p *editProbe, _ *capabilityport.EditInput) { p.admit = cause }, all[:4], "cause", nil},
		{"admission", func(p *editProbe, _ *capabilityport.EditInput) { p.refusal = ledger.Frozen }, all[:4], usedCode, nil},
		{"validation", func(_ *editProbe, in *capabilityport.EditInput) { in.Operation.Edits[0].NewText = "old" },
			append(slices.Clone(all[:4]), "finish"), invalidCode, []bool{true}},
		{"authority", func(p *editProbe, _ *capabilityport.EditInput) { p.open = cause }, append(slices.Clone(all[:5]), "finish"), "cause", []bool{true}},
		{"execution", func(p *editProbe, _ *capabilityport.EditInput) { p.execute = cause }, all, "cause", []bool{false}},
		// The effect may have happened: an answer to another question settles
		// nothing.
		{"crossed answer", func(p *editProbe, _ *capabilityport.EditInput) { p.answer.OperationID = "other" }, all, crossedCode, []bool{false}},
		{"no answer", func(p *editProbe, _ *capabilityport.EditInput) { p.answer = nil }, all, crossedCode, []bool{false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, in := &editProbe{answer: editCompleted("durable")}, editInput()
			test.fail(p, &in)
			out, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
				Selected: editSelected,
				Input:    in,
			})
			if !slices.Equal(p.calls, test.calls) {
				t.Fatal("order", p.calls)
			}
			if editSaid(err) != test.said || (out != nil) != (err == nil) || err == nil && (out != p.answer || !reflect.DeepEqual(p.edited, in.Operation) || p.under != in.Authority) {
				t.Fatal(out, err)
			}
			var got []bool
			for _, o := range p.outcomes {
				got = append(got, o.Settled)
				if o.Failure != err {
					t.Fatal("the record keeps another failure", o.Failure)
				}
			}
			if !slices.Equal(got, test.settled) {
				t.Fatal("settlement", got)
			}
			// Only a started execution is retained.
			if len(p.retained) == 1 && (p.retained[0] != nil) != slices.Contains(p.calls, "execute") {
				t.Fatal("retained observer", p.retained)
			}
			if len(p.retained) == 1 && p.retained[0] != nil && p.retained[0] != repoport.SettingsObserver(editRetained{p}) {
				t.Fatal("the record keeps the execution, with the edit", p.retained)
			}
		})
	}
}

func TestExecuteSettlesOnlyADurableTerminal(t *testing.T) {
	const unknown = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
	for _, test := range []struct {
		answer  *mutation.Outcome
		settled bool
	}{
		{editCompleted("durable"), true},
		{editEnded("failed", "WORKSPACE_NOT_FOUND", "durable"), true},
		{editEnded("outcome_unknown", unknown, "durable"), false},
		{editCompleted("memory_only"), false},
		{editEnded("failed", "WORKSPACE_NOT_FOUND", "memory_only"), false},
	} {
		p := &editProbe{answer: test.answer}
		if out, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
			Selected: editSelected,
			Input:    editInput(),
		}); err != nil || out != test.answer {
			t.Fatal(out, err)
		}
		if len(p.outcomes) != 1 || p.outcomes[0].Settled != test.settled {
			t.Fatal(test.answer.Phase, test.answer.Publication, p.outcomes)
		}
	}
}

// What has no form is refused before the ledger is asked. A bound of the whole
// request is judged after the renewal and before the operation ID is consumed.
func TestExecuteJudgesItsBoundsOnTheirSideOfTheRenewal(t *testing.T) {
	text := func(old, next string) func(*capabilityport.EditInput) {
		return func(in *capabilityport.EditInput) {
			in.Operation.Edits = []mutation.TextEdit{{OldText: old, NewText: next}}
		}
	}
	edits := func(n int) func(*capabilityport.EditInput) {
		return func(in *capabilityport.EditInput) {
			in.Operation.Edits = slices.Repeat([]mutation.TextEdit{{OldText: "old", NewText: "new"}}, n)
		}
	}
	most := strings.Repeat("x", 256*1024)
	for name, change := range map[string]func(*capabilityport.EditInput){
		"no edits":          edits(0),
		"129 edits":         edits(129),
		"workspace":         func(in *capabilityport.EditInput) { in.WorkspaceID = "" },
		"no path":           func(in *capabilityport.EditInput) { in.Operation.RelativePath = "" },
		"long path":         func(in *capabilityport.EditInput) { in.Operation.RelativePath = strings.Repeat("я", 2049) },
		"hash":              func(in *capabilityport.EditInput) { in.Operation.ExpectedSHA256 = strings.Repeat("A", 64) },
		"nothing to find":   text("", "new"),
		"long old text":     text(most+"x", "new"),
		"long new text":     text("old", most+"x"),
		"fence":             func(in *capabilityport.EditInput) { in.Authority.Fence = "" },
		"store revision":    func(in *capabilityport.EditInput) { in.Authority.StoreRevision = "03" },
		"settings revision": func(in *capabilityport.EditInput) { in.Authority.SettingsRevision = "-1" },
		"generation":        func(in *capabilityport.EditInput) { in.Authority.Generation = "18446744073709551616" },
		"digest":            func(in *capabilityport.EditInput) { in.Authority.ApprovalDigest = "c" },
		"publication":       func(in *capabilityport.EditInput) { in.Authority.PublishOperationID = "" },
	} {
		p, in := &editProbe{}, editInput()
		change(&in)
		if out, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
			Selected: editSelected,
			Input:    in,
		}); out != nil || editSaid(err) != invalidCode || len(p.calls) != 0 {
			t.Error(name, out, err, p.calls)
		}
	}
	p := &editProbe{}
	if _, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
		Selected: mutation.SettingsSelection{},
		Input:    editInput(),
	}); editSaid(err) != invalidCode || len(p.calls) != 0 {
		t.Error("no operation", err, p.calls)
	}

	renewed := []string{"check", "renew", "bound"}
	for name, change := range map[string]func(*editProbe, *capabilityport.EditInput){
		"size": func(p *editProbe, _ *capabilityport.EditInput) {
			p.size = 512*1024 - publicationSize(editInput().Authority) + 1
		},
		"unreadable size":   func(p *editProbe, _ *capabilityport.EditInput) { p.bound = errors.New("cause") },
		"unsafe generation": func(_ *editProbe, in *capabilityport.EditInput) { in.Authority.Generation = "9007199254740992" },
	} {
		p, in := &editProbe{}, editInput()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
			Selected: editSelected,
			Input:    in,
		}); out != nil || editSaid(err) != invalidCode || !slices.Equal(p.calls, renewed) {
			t.Error(name, out, err, p.calls)
		}
	}

	for name, change := range map[string]func(*editProbe, *capabilityport.EditInput){
		"128 edits": func(_ *editProbe, in *capabilityport.EditInput) { edits(128)(in) },
		"text":      func(_ *editProbe, in *capabilityport.EditInput) { text(most, most[:1])(in) },
		"size": func(p *editProbe, _ *capabilityport.EditInput) {
			p.size = 512*1024 - publicationSize(editInput().Authority)
		},
	} {
		p, in := &editProbe{answer: editCompleted("durable")}, editInput()
		change(p, &in)
		if out, err := p.service().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
			Selected: editSelected,
			Input:    in,
		}); err != nil || out != p.answer {
			t.Error("the largest", name, "is refused", err)
		}
	}
}
