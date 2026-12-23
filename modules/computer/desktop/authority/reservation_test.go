package authority

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/modules/computer/app/services/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

// free is a connector whose slot is free and a journal with nothing pending.
type free struct {
	capability.ExecutionConnector
	capability.OriginalStops
}

func (free) Claim() (func(), bool)                              { return func() {}, true }
func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

func TestTheKeyChangeAsksTheOwnerOfTheAuthority(t *testing.T) {
	ctx := context.Background()
	asked := Reservation{Authority: service.New(service.Dependencies{Connector: free{}, Stops: free{}})}
	release, answer := asked.ReserveKeyChange(ctx)
	if release == nil || answer.Status != capability.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	if second, refused := asked.ReserveKeyChange(ctx); second != nil ||
		refused.Status != capability.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", refused.Status, refused.Code)
	}
	release()
	if again, _ := asked.ReserveKeyChange(ctx); again == nil {
		t.Fatal("the released reservation was refused")
	}
}
