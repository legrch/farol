package folder

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// A closed desktop, which one that has told nothing is too, keeps no new pick
// and drops none.
func TestAClosedDesktopPicksNothing(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	closed := folder.Facts{Closed: true}
	pending := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
	s.deps.Desktop = desktopFacts(func() folder.Facts { return closed })
	expect(t, must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()})).Outcome, connector.RecordRefused, folder.CodeAuthority)
	expect(t, must[*DiscardResult](t)(s.Discard(ctx, DiscardCommand{})).Outcome, connector.RecordRefused, folder.CodeAuthority)
	expect(t, must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{SelectionID: pending.SelectionID},
	})).Outcome(), connector.RecordDone, "")
}

const added = "/farol-folders/new"

// pickInvalid is an answer that no picker gives.
const pickInvalid folder.PickAnswer = "invalid"

func chosen() folder.Picked {
	return folder.Picked{
		Answer: folder.PickChosen,
		Root:   added,
		Label:  " new ",
		Identity: authority.RootIdentity{
			Device: "1",
			Inode:  "40",
		},
	}
}

func TestWhatIsNoPick(t *testing.T) {
	ctx := context.Background()
	_, s := opened(t, "ready")
	s.deps.Desktop = desktopFacts(func() folder.Facts { return folder.Facts{Closed: true} })
	relative := chosen()
	relative.Root = "new"
	unmeasured := chosen()
	unmeasured.Identity = authority.RootIdentity{}
	for name, one := range map[string]struct {
		picked folder.Picked
		code   string
	}{
		"cancelled": {folder.Picked{Answer: folder.PickCancelled}, folder.CodeCancelled},
		"invalid":   {folder.Picked{Answer: pickInvalid}, folder.CodeSelection},
		"relative":  {relative, folder.CodeSelection},
		"identity":  {unmeasured, folder.CodeSelection},
	} {
		result := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: one.picked}))
		if result.Status != connector.RecordRefused || result.Code != one.code {
			t.Error(name, result.Code)
		}
	}
}
