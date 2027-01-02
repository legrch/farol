package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// A settlement alone takes the second reading as the proof of the first, when
// nothing was withdrawn: one change, one write, no retry.
func TestASettlementAcceptsItsOwnSecondReading(t *testing.T) {
	calls := 0
	bump := func(d *document.Object) (*document.Object, error) {
		calls++
		return d.With("revision", d.Count("revision")+1), nil
	}
	for name, settle := range map[string]bool{
		"a settlement":     true,
		"any other change": false,
	} {
		s, w := open(t, verified(t))
		calls = 0
		// The first reading is the settlement's durable check.
		skip := 0
		if settle {
			skip = 1
		}
		got := change(t, s, request.Change{
			Edit:   bump,
			Settle: settle,
		})
		outcome(t, got, Done, "")
		w.order()
		s.deps.Documents = &late{
			world: w,
			after: skip,
		}
		got = change(t, s, request.Change{
			Edit:   bump,
			Settle: settle,
		})
		if settle && got.Status != Done || !settle && got.Status != Unknown || calls != 2 || w.order() != "save" {
			t.Error(name, got.Status, got.Code, calls)
		}
	}
}

// late fails one reading after letting some through.
type late struct {
	*world
	after int
	done  bool
}
