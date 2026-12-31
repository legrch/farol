package write

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Without this root's own ledger nothing is admitted or looked at.
func TestMutationDependenciesNeedTheOwnLedger(t *testing.T) {
	for name, writer := range map[string]func() Writer{
		"no connector": nil,
		"no owner":     func() Writer { return Writer{} },
		"foreign":      func() Writer { return Writer{Records: ownRecords{view: newLedger()}} },
		"unread":       func() Writer { return Writer{Records: unreadRecords{}, Joined: true} },
		"no view":      func() Writer { return Writer{Records: ownRecords{}, Joined: true} },
	} {
		c := New(Dependencies{Writer: writer})
		if c.Ready() {
			t.Fatal(name, "ready")
		}
		started, err := c.Begin(context.Background(), capability.WriteAttempt{OperationID: "op"})
		requireCode(t, err, "COMPUTER_INVALID_REQUEST")
		found, unfound := c.Find("op", "work", "note.md")
		requireCode(t, unfound, "COMPUTER_INVALID_REQUEST")
		if started != nil || found != nil {
			t.Fatal(name, "answered")
		}
	}
	if !over(newLedger()).Ready() {
		t.Fatal("an own ledger is not ready")
	}
}
