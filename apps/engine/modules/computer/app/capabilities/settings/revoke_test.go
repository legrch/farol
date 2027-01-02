package settings

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A save that was sent and left the old file ends no hold, whatever the
// withdrawal before it came to.
func TestASentSaveThatLeftTheOldFileKeepsTheHold(t *testing.T) {
	for name, row := range map[string]struct {
		withdraw error
		asked    context.Context
	}{
		"a Stop refused the withdrawal": {errStop, context.WithValue(t.Context(), capabilityport.NothingStopped{}, true)},
		"the withdrawal failed":         {errPort, t.Context()},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.withdraw, w.submit, w.stays = row.withdraw, errPort, true
			got := s.Change(asOwner(row.asked), removal)
			outcome(t, got, Unknown, codeWriteFailed)
			withheld(t, s, w, true)
			withheld(t, relaunch(t, w), w, true)
		})
	}
}
