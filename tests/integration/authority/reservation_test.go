package authority_test

import (
	"context"
	"testing"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// keyed is what stands around a key change and a rename beside it.
type keyed struct {
	capabilityport.AuthorityRecords
	capabilityport.OriginalStops
	capabilityport.Admissions
	capabilityport.AuthorityStarts
	capabilityport.AuthoritySlot

	claimed bool
	busy    bool
	pending bool
	unread  bool
}

func (*keyed) Current(context.Context) *document.Object { return nil }
func (*keyed) Facts() host.Facts                        { return host.Facts{} }
func (*keyed) State() connector.Process                 { return connector.Process{} }
func (k *keyed) Busy() bool                             { return k.busy || k.claimed }

func (k *keyed) Claim() func() {
	if k.Busy() {
		return nil
	}
	k.claimed = true
	return func() { k.claimed = false }
}

func (k *keyed) Status(context.Context) (journal.StopLedger, error) {
	ledger := journal.StopLedger{}
	if k.pending {
		ledger.Entries = []journal.StopEntry{{Phase: journal.StopEffectIntent}}
	}
	if k.unread {
		return ledger, errSynthetic
	}
	return ledger, nil
}

func (*keyed) Record(context.Context, request.Change) connector.Recorded {
	return connector.Recorded{Status: connector.RecordDone}
}

func (*keyed) Announce(context.Context, request.Change) func(bool) string {
	return func(bool) string { return "" }
}

func TestTheKeyChangeHoldsTheAuthorityAndTheSlot(t *testing.T) {
	ctx := context.Background()
	w := &keyed{}
	held := reservationcap.New(reservationcap.Deps{
		Desktop: w,
		Slot:    w,
		Stops:   w,
		Starts:  w,
		Records: w,
	})
	changes := authoritycap.New(authoritycap.Deps{
		Records:     w,
		Stops:       w,
		Desktop:     w,
		Starts:      w,
		Slot:        w,
		Reservation: held,
		Commanded:   func(context.Context, bool) {},
	})
	reserved := held.ReserveKeyChange(ctx)
	if reserved.Recorded.Status != connector.RecordDone || reserved.Release == nil || !w.claimed {
		t.Fatal(reserved)
	}
	other, err := changes.Apply(ctx, authoritycap.ApplyCommand{Command: `{"kind":"computer.rename","name":"x"}`,
		Change: &authority.Change{
			Kind:  "rename",
			Input: []byte(`{"name":"x"}`),
		}})
	must(t, err)
	if other.Status != authoritycap.Refused || other.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || other.HeldBy != capabilityport.HolderChange {
		t.Fatal("a change beside the key change", other.Status, other.Code)
	}
	if again := held.ReserveKeyChange(ctx); again.Release != nil || again.Recorded.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", again.Recorded.Code)
	}
	reserved.Release()
	if w.claimed {
		t.Fatal("the slot is kept")
	}
	// Also where the journal can no longer be read.
	for _, unread := range []bool{false, true} {
		w.pending, w.unread = true, unread
		if refused := held.ReserveKeyChange(ctx); refused.Release != nil || refused.Recorded.Code != "AUTHORITY_STOP_UNFINISHED" || w.claimed {
			t.Fatal("over an unfinished stop", refused.Recorded.Code)
		}
	}
	w.pending = false
	if refused := held.ReserveKeyChange(ctx); refused.Release != nil || refused.Recorded.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || w.claimed {
		t.Fatal("over a journal that cannot be read", refused.Recorded.Code)
	}
	w.unread, w.busy = false, true
	if refused := held.ReserveKeyChange(ctx); refused.Release != nil || refused.Recorded.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("beside a connector task", refused.Recorded.Code)
	}
	w.busy = false
	if free := held.ReserveKeyChange(ctx); free.Release == nil {
		t.Fatal("a refused key change kept the authority", free.Recorded.Code)
	}
}
