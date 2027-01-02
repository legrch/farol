package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestAdmissionsReadCurrentFactsBeforeTheSlot(t *testing.T) {
	c := New(confirmed{})
	ask := c.Admissions(func() bool {
		// A push that arrives now is too late for the facts already sampled.
		c.Push(1, host.Snapshot{})
		return true
	})
	if got := ask(); got != (folder.Facts{
		Closed:     true,
		Connecting: true,
	}) {
		t.Fatal("stale admissions", got)
	}
	if got := ask(); got != (folder.Facts{
		Closed:     false,
		Connecting: true,
	}) {
		t.Fatal("the facts are not read at each asking", got)
	}
}
