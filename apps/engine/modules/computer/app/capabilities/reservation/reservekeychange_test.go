package reservation

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

func (free) Claim() func() { return func() {} }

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
		Records: noRecords{},
	})
	answer := asked.ReserveKeyChange(ctx)
	if answer.Release == nil || answer.Recorded.Status != connector.RecordDone {
		t.Fatal(answer.Recorded.Status, answer.Recorded.Code)
	}
	if refused := asked.ReserveKeyChange(ctx); refused.Release != nil ||
		refused.Recorded.Status != connector.RecordRefused || refused.Recorded.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", refused.Recorded.Status, refused.Recorded.Code)
	}
	if held := asked.HoldChange(ctx); held != nil {
		t.Fatal("a change beside the key change")
	}
	answer.Release()
	free := asked.HoldChange(ctx)
	if free == nil {
		t.Fatal("the released reservation was refused")
	}
	if beside := asked.ReserveKeyChange(ctx).Release; beside != nil {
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
	if held := asked.HoldChange(ctx); held != nil {
		t.Fatal("a change beside a publication")
	}
	published()
	if again := asked.ReserveKeyChange(ctx).Release; again == nil {
		t.Fatal("the released reservation was refused")
	}
	// Without its owner nothing is reserved.
	if refused := (*Capability)(nil).ReserveKeyChange(ctx); refused.Release != nil || refused.Recorded.Status != connector.RecordRefused {
		t.Fatal(refused)
	}
	if held := (*Capability)(nil).HoldChange(ctx); held != nil {
		t.Fatal("held without an owner")
	}
	if none := (*Capability)(nil).HoldStart(ctx); none != nil || !(*Capability)(nil).Held(ctx) {
		t.Fatal("a start was let in without an owner")
	}
	if (*Capability)(nil).Stands(ctx) {
		t.Fatal("a hold was proved without an owner")
	}
	if none, refused := (*Capability)(nil).HoldPublication(ctx); none != nil || refused != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("published without an owner", refused)
	}
}

// noRecords holds no document for a refusal to show.
type noRecords struct {
	capabilityport.AuthorityRecords
}

func (noRecords) Current(context.Context) *document.Object { return nil }
