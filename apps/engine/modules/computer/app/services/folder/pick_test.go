package folder

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// A closed desktop, which one that has told nothing is too, keeps no new pick
// and drops none.
func TestAClosedDesktopPicksNothing(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	closed := Facts{Closed: true}
	pending := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
	expect(t, must[*PickResult](t)(s.Pick(ctx, PickCommand{Facts: closed, Picked: chosen()})).Outcome, Refused, rules.CodeAuthority)
	expect(t, must[*DiscardResult](t)(s.Discard(ctx, DiscardCommand{Facts: closed})).Outcome, Refused, rules.CodeAuthority)
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: pending.SelectionID})).Outcome, Done, "")
}
