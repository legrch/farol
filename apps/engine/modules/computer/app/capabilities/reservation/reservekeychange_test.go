package reservation

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// free is a connector whose slot is free and a journal with nothing pending.
type free struct {
	capabilityport.AuthorityStarts
	capabilityport.AuthoritySlot
	capabilityport.OriginalStops
	capabilityport.Admissions
}

func (free) Claim() (func(), bool) { return func() {}, true }

func (free) State() connector.Process { return connector.Process{} }

func (free) Facts() host.Facts { return host.Facts{} }

func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

func TestTheKeyChangeAsksTheOwnerOfTheAuthority(t *testing.T) {
	ctx := context.Background()
	asked := New(Deps{
		Starts:  free{},
		Slot:    free{},
		Stops:   free{},
		Desktop: free{},
	})
	release, answer := asked.ReserveKeyChange(ctx)
	if release == nil || answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	if second, refused := asked.ReserveKeyChange(ctx); second != nil ||
		refused.Status != connector.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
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
	if beside, refused := asked.HoldPublication(ctx); beside != nil || refused != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a publication beside a change", refused)
	}
	free()
	published, refused := asked.HoldPublication(ctx)
	if published == nil || refused != "" {
		t.Fatal("the released reservation was refused", refused)
	}
	if _, held := asked.HoldChange(ctx); held {
		t.Fatal("a change beside a publication")
	}
	published()
	if again, _ := asked.ReserveKeyChange(ctx); again == nil {
		t.Fatal("the released reservation was refused")
	}
	// Without its owner nothing is reserved.
	if none, refused := (*Capability)(nil).ReserveKeyChange(ctx); none != nil || refused.Status != connector.RecordRefused {
		t.Fatal(refused)
	}
	if _, held := (*Capability)(nil).HoldChange(ctx); held {
		t.Fatal("held without an owner")
	}
	if none, held := (*Capability)(nil).HoldStart(ctx); held || none != nil || !(*Capability)(nil).Held(ctx) {
		t.Fatal("a start was let in without an owner")
	}
	if (*Capability)(nil).Stands(ctx) {
		t.Fatal("a hold was proved without an owner")
	}
	if none, refused := (*Capability)(nil).HoldPublication(ctx); none != nil || refused != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("published without an owner", refused)
	}
}
