package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A save that was sent and left the old file ends no hold, whatever the
// withdrawal before it came to.
func TestASentSaveThatLeftTheOldFileKeepsTheHold(t *testing.T) {
	for name, row := range map[string]struct {
		withdraw error
		asked    context.Context
	}{
		"a Stop refused the withdrawal": {errStop, context.WithValue(t.Context(), capability.NothingStopped{}, true)},
		"the withdrawal failed":         {errPort, t.Context()},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.withdraw, w.submit, w.stays = row.withdraw, errPort, true
			got, err := bind(s, removal).Change(ByOwner(row.asked), ChangeCommand{})
			if err != nil {
				t.Fatal(err)
			}
			outcome(t, got.Outcome, Unknown, codeWriteFailed)
			withheld(t, s, w, true)
			withheld(t, relaunch(t, w), w, true)
		})
	}
}
