package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

const added = "/farol-folders/new"

func chosen() Picked {
	return Picked{Answer: PickChosen, Root: added, Label: " new ", Identity: authority.RootIdentity{Device: "1", Inode: "40"}}
}

func TestAPickIsUsedOnceAndMeasuredAgain(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
	expect(t, picked.Outcome, Done, "")
	first := must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID}))
	expect(t, first.Outcome, Done, "")
	if first.WorkspaceID == "" {
		t.Fatal("the folder is not named")
	}
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID})).Outcome, Refused, rules.CodeSelection)
	// Approving it again names the same folder.
	again := chosen()
	second := must[*AddResult](t)(s.Add(ctx, AddCommand{Picked: &again}))
	if second.WorkspaceID != first.WorkspaceID {
		t.Fatal(second.WorkspaceID, first.WorkspaceID)
	}
	w.disk[added] = authority.RootIdentity{Device: "1", Inode: "41"}
	writes := w.called("add")
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{Picked: &again})).Outcome, Refused, rules.CodeRootChanged)
	if w.called("add") != writes {
		t.Fatal("a replaced folder reached the writer")
	}
}

func TestAPickEnds(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	for _, ends := range []func(){
		func() { w.now = w.now.Add(rules.PickLifetime) },
		func() { must[*DiscardResult](t)(s.Discard(ctx, DiscardCommand{})) },
	} {
		picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
		ends()
		expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID})).Outcome, Refused, rules.CodeSelection)
	}
}

func TestWhatIsNoPick(t *testing.T) {
	ctx := context.Background()
	_, s := opened(t, "ready")
	relative := chosen()
	relative.Root = "new"
	unmeasured := chosen()
	unmeasured.Identity = authority.RootIdentity{}
	for name, one := range map[string]struct {
		picked Picked
		code   string
	}{
		"cancelled": {Picked{Answer: PickCancelled}, rules.CodeCancelled},
		"invalid":   {Picked{Answer: PickInvalid}, rules.CodeSelection},
		"relative":  {relative, rules.CodeSelection},
		"identity":  {unmeasured, rules.CodeSelection},
	} {
		result := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: one.picked, Facts: Facts{Agent: true}}))
		if result.Status != Refused || result.Code != one.code {
			t.Error(name, result.Code)
		}
	}
	agent := Facts{Agent: true}
	expect(t, must[*PickResult](t)(s.Pick(ctx, PickCommand{Facts: agent, Picked: chosen()})).Outcome, Refused, rules.CodeAgent)
	expect(t, must[*PickResult](t)(s.Pick(ctx, PickCommand{Facts: Facts{Closed: true}, Picked: chosen()})).Outcome, Refused, rules.CodeAuthority)
	expect(t, must[*DiscardResult](t)(s.Discard(ctx, DiscardCommand{Facts: agent})).Outcome, Refused, rules.CodeAgent)
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{Facts: agent})).Outcome, Refused, rules.CodeAgent)
}
