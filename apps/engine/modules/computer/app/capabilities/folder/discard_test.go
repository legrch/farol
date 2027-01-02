package folder

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAPickEnds(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	for _, ends := range []func(){
		func() { w.now = w.now.Add(folder.PickLifetime) },
		func() { must[*DiscardResult](t)(s.Discard(ctx, DiscardCommand{})) },
	} {
		picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
		ends()
		expect(t, must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
			Facts:    folder.Facts{},
			Addition: authority.Addition{SelectionID: picked.SelectionID},
		})).Outcome(), connector.RecordRefused, folder.CodeSelection)
	}
}
