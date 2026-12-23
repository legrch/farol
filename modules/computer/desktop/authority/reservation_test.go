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
	capability.Admissions
}

func (free) Claim() (func(), bool)                              { return func() {}, true }
func (free) Closed() bool                                       { return false }
func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

func TestTheKeyChangeAsksTheOwnerOfTheAuthority(t *testing.T) {
	ctx := context.Background()
	asked := Reservation{Authority: service.New(service.Dependencies{Connector: free{}, Stops: free{}, Desktop: free{}})}
	release, answer := asked.ReserveKeyChange(ctx)
	if release == nil || answer.Status != capability.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	if second, refused := asked.ReserveKeyChange(ctx); second != nil ||
		refused.Status != capability.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", refused.Status, refused.Code)
	}
	if _, held := asked.HoldChange(ctx); held {
		t.Fatal("a change beside the key change")
	}
	release()
	free, held := asked.HoldChange(ctx)
	if !held {
		t.Fatal("the released reservation was refused")
	}
	if beside, _ := asked.ReserveKeyChange(ctx); beside != nil {
		t.Fatal("a key change beside a change")
	}
	free()
	if again, _ := asked.ReserveKeyChange(ctx); again == nil {
		t.Fatal("the released reservation was refused")
	}
	// Without its owner nothing is reserved.
	if none, refused := (Reservation{}).ReserveKeyChange(ctx); none != nil || refused.Status != capability.RecordRefused {
		t.Fatal(refused)
	}
	if _, held := (Reservation{}).HoldChange(ctx); held {
		t.Fatal("held without an owner")
	}
}
