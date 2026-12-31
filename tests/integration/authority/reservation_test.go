package authority_test

import (
	"context"
	"testing"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// keyed is what stands around a key change and a rename beside it.
type keyed struct {
	capability.AuthorityRecords
	capability.OriginalStops
	capability.Admissions
	capability.AuthorityStarts
	capability.AuthoritySlot
	capability.AuthorityChanges

	claimed, busy, pending, unread bool
}

func (*keyed) Current(context.Context) *document.Object { return nil }
func (*keyed) Facts() host.Facts                        { return host.Facts{} }
func (*keyed) State() connector.Process                 { return connector.Process{} }
func (k *keyed) Busy() bool                             { return k.busy || k.claimed }

func (k *keyed) Claim() (func(), bool) {
	if k.Busy() {
		return nil, false
	}
	k.claimed = true
	return func() { k.claimed = false }, true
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

func (*keyed) ByOwner(ctx context.Context) context.Context { return ctx }

func (*keyed) Applied(authority.Change) (func(context.Context) (connector.Recorded, error), error) {
	return func(context.Context) (connector.Recorded, error) {
		return connector.Recorded{Status: connector.RecordDone}, nil
	}, nil
}

func (*keyed) Announced(authority.Change) func(context.Context) func(bool) string {
	return func(context.Context) func(bool) string { return func(bool) string { return "" } }
}

func TestTheKeyChangeHoldsTheAuthorityAndTheSlot(t *testing.T) {
	ctx := context.Background()
	w := &keyed{}
	held := reservationcap.New(reservationcap.Dependencies{Desktop: w, Slot: w, Stops: w, Starts: w, Records: w})
	changes := authoritycap.New(authoritycap.Dependencies{Records: w, Stops: w, Desktop: w, Starts: w, Slot: w,
		Reservation: held, Changes: w, Commanded: func(context.Context, bool) {}})
	release, reserved := held.ReserveKeyChange(ctx)
	if reserved.Status != connector.RecordDone || release == nil || !w.claimed {
		t.Fatal(reserved)
	}
	other, err := changes.Apply(ctx, authoritycap.ApplyCommand{Command: `{"kind":"computer.rename","name":"x"}`,
		Change: &authority.Change{Kind: "rename", Input: []byte(`{"name":"x"}`)}})
	must(t, err)
	if other.Status != authoritycap.Refused || other.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || other.HeldBy != capability.HolderChange {
		t.Fatal("a change beside the key change", other.Status, other.Code)
	}
	if release, again := held.ReserveKeyChange(ctx); release != nil || again.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", again.Code)
	}
	release()
	if w.claimed {
		t.Fatal("the slot is kept")
	}
	// Also where the journal can no longer be read.
	for _, unread := range []bool{false, true} {
		w.pending, w.unread = true, unread
		if release, refused := held.ReserveKeyChange(ctx); release != nil || refused.Code != "AUTHORITY_STOP_UNFINISHED" || w.claimed {
			t.Fatal("over an unfinished stop", refused.Code)
		}
	}
	w.pending = false
	if release, refused := held.ReserveKeyChange(ctx); release != nil || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || w.claimed {
		t.Fatal("over a journal that cannot be read", refused.Code)
	}
	w.unread, w.busy = false, true
	if release, refused := held.ReserveKeyChange(ctx); release != nil || refused.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("beside a connector task", refused.Code)
	}
	w.busy = false
	if release, free := held.ReserveKeyChange(ctx); release == nil {
		t.Fatal("a refused key change kept the authority", free.Code)
	}
}
