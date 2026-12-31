package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Holding asks nothing of the protected store: none is shown served and the
// root's fence is withdrawn. A fence that cannot move proves nothing.
func TestDocumentsHoldWithoutTheStore(t *testing.T) {
	d := newDocumented(t)
	if done, err := d.publish(t, kept(t, bound), nil); !done || err != nil {
		t.Fatal(done, err)
	}
	statuses, claimed := d.statuses, len(d.claimed)
	if err := d.Hold(t.Context()); err != nil || d.Served().Kind != settings.ServedNone || d.state(t).Revision != 2 || d.statuses != statuses || len(d.claimed) != claimed {
		t.Fatal(err, d.Served().Kind, d.state(t).Revision)
	}
	d.dependencies.Root = stuckRoot{d.dependencies.Root}
	if err := d.Hold(t.Context()); err == nil {
		t.Fatal("a failed hold reads as proven")
	}
}
