package write

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Without this root's own ledger nothing is admitted or looked at.
func TestMutationDependenciesNeedTheOwnLedger(t *testing.T) {
	for name, writer := range map[string]func() Writer{
		"no connector": nil,
		"no owner":     func() Writer { return Writer{} },
		"foreign":      func() Writer { return Writer{Records: ownRecords{view: newLedger()}} },
		"unread": func() Writer {
			return Writer{
				Records: unreadRecords{},
				Joined:  true,
			}
		},
		"no view": func() Writer {
			return Writer{
				Records: ownRecords{},
				Joined:  true,
			}
		},
	} {
		var d Deps
		if writer != nil {
			d.Writer = writerStub(writer)
		}
		c := New(d)
		if c.Ready() {
			t.Fatal(name, "ready")
		}
		started, err := c.Begin(context.Background(), capabilityport.WriteAttempt{OperationID: "op"})
		requireCode(t, err, "COMPUTER_INVALID_REQUEST")
		found, unfound := c.Find(capabilityport.WriteFindParams{
			Operation: "op",
			Workspace: "work",
			Path:      "note.md",
			Caller:    identity.ChatGPT,
		})
		requireCode(t, unfound, "COMPUTER_INVALID_REQUEST")
		if started != nil || found != nil {
			t.Fatal(name, "answered")
		}
	}
	if !over(newLedger()).Ready() {
		t.Fatal("an own ledger is not ready")
	}
}
