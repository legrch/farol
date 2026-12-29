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
		"invalid":   {Picked{Answer: pickInvalid}, rules.CodeSelection},
		"relative":  {relative, rules.CodeSelection},
		"identity":  {unmeasured, rules.CodeSelection},
	} {
		result := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: one.picked, Facts: Facts{Closed: true}}))
		if result.Status != Refused || result.Code != one.code {
			t.Error(name, result.Code)
		}
	}
}
