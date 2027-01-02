package retained

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestRemoveAnswersWhatTheStoreProved(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		answer repoport.SavedConversationWrite
		want   error
		kind   failure.Kind
		state  string
	}{
		{repoport.SavedConversationWritten, nil, 0, "new"},
		{repoport.SavedConversationRefused, ErrUnavailable, failure.Refused, "retained"},
		{repoport.SavedConversationUnproven, errUnconfirmed, failure.Unknown, "unavailable"},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.answer = row.answer
		got, err := service.Remove(ctx)
		if row.want == nil {
			if err != nil || got.State != "new" || d.record != nil {
				t.Error(row.answer, got, err)
			}
		} else if got != nil || !errors.Is(err, row.want) || failure.Of(err) != row.kind {
			t.Error(row.answer, got, err)
		}
		known, err := service.Recover(ctx, "")
		if err != nil || string(known.State) != row.state {
			t.Error(row.answer, known, err)
		}
	}
}

// The reset gives the unsettled operation up before the record goes, so the next
// start does not take it up again.
func TestRemoveDismissesTheSharedOperationFirst(t *testing.T) {
	ctx := context.Background()
	d := written(stored())
	d.shared = shared(operation.Intended, "")
	service, _ := recovered(t, d)
	if _, err := service.Remove(ctx); err != nil || d.record != nil || d.shared.dismissals != 1 {
		t.Fatal(err, d.record, d.shared.dismissals)
	}
	saves := d.saves
	if _, next := recovered(t, d); next != (capabilityport.SavedRecovery{Known: told("new")}) || d.saves != saves {
		t.Error("the reset was undone", next)
	}
}

func TestRemoveKeepsTheRecordWhenTheOperationStays(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		undropped error
		want      error
		after     conversation.View
	}{
		{failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED"), ErrUnavailable, "retained"},
		{failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED"), errUnconfirmed, "unavailable"},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.shared.undropped = row.undropped
		got, err := service.Remove(ctx)
		if got != nil || !errors.Is(err, row.want) || d.record == nil || d.saves != 0 {
			t.Error(row.after, got, err, d.saves)
		}
		if known, _ := service.Recover(ctx, ""); known.State != row.after {
			t.Error(row.after, known)
		}
	}
}

// The dismissal is written before the record goes. Where the record then stays,
// something was written all the same, so the reset is not a refusal.
func TestRemoveIsUnconfirmedWhereTheRecordOutlivesTheDismissal(t *testing.T) {
	ctx := context.Background()
	for _, answer := range []repoport.SavedConversationWrite{repoport.SavedConversationRefused, repoport.SavedConversationUnproven} {
		d := written(stored())
		d.shared = shared(operation.Intended, "")
		service, _ := recovered(t, d)
		d.answer = answer
		got, err := service.Remove(ctx)
		if got != nil || !errors.Is(err, errUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Error(answer, got, err)
		}
		if known, err := service.Recover(ctx, ""); err != nil || known.State != "unavailable" {
			t.Error(answer, known, err)
		}
	}
}

// The answer names the operation it gave up, so that the desktop forgets the
// result it holds of that one and of no other.
func TestRemoveNamesTheOperationItDismissed(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		held ledger
		want string
	}{
		{shared(operation.Retained, operation.Completed), action},
		{shared(operation.Prepared, ""), ""},
		{ledger{}, ""},
	} {
		d := written(stored())
		d.shared = row.held
		service, _ := recovered(t, d)
		got, err := service.Remove(ctx)
		if err != nil || got.Dismissed != row.want {
			t.Error(row.held.held.Phase, got, err)
		}
	}
}

type changingGate struct {
	sync.Mutex
	changed chan struct{}
}

func (g *changingGate) Lock() {
	g.Mutex.Lock()
	close(g.changed)
}

func TestResetRefusesBeforeEitherWrite(t *testing.T) {
	for _, row := range []struct {
		name    string
		busy    bool
		pending bool
		review  bool
		changed bool
		missing bool
		err     error
		want    error
	}{
		{name: "busy before preview", busy: true, pending: true, review: true, want: domain.ErrPreviewBusy},
		{name: "preview before review", pending: true, review: true, want: domain.ErrPreviewPending},
		{name: "preview", pending: true, want: domain.ErrPreviewPending},
		{name: "review", review: true, want: domain.ErrTaskReview},
		{name: "changed while waiting", changed: true, want: ErrUnavailable},
		{name: "unanswered", err: errors.New("offline"), want: ErrUnavailable},
		{name: "no validity signal", missing: true, want: ErrUnavailable},
	} {
		t.Run(row.name, func(t *testing.T) {
			record := stored()
			d := written(record)
			d.shared = shared(operation.Intended, "")
			s, _ := recovered(t, d)
			before := s.known()
			slot := &lane{busy: row.busy}
			if row.pending {
				slot.held = &capabilityport.Preview{ID: "preview"}
			}
			s.parts.Previews = slot
			fact := outcome{
				unknown: row.review,
				err:     row.err,
			}
			if !row.missing {
				fact.changed = make(chan struct{})
			}
			if row.changed {
				s.parts.Gate = &changingGate{changed: fact.changed}
			}
			s.parts.Settings = fact
			got, err := s.Remove(context.Background())
			if got != nil || !errors.Is(err, row.want) || failure.Of(err) != failure.Refused {
				t.Fatal(got, err)
			}
			if released := len(slot.released) == 1 && slot.released[0] == slot.held; released == row.busy || d.shared.dismissals != 0 || d.saves != 0 || d.record != record || s.known() != before {
				t.Fatal(slot.released, d.shared.dismissals, d.saves, d.record, s.known())
			}
		})
	}
}

// A preview given to Send belongs to the turn now and holds no reset up. The
// reset leaves the slot what it held.
func TestResetWaitsOnlyForAPreviewThatWasNotGiven(t *testing.T) {
	for _, row := range []struct {
		held *capabilityport.Preview
		want error
	}{{nil, nil}, {&capabilityport.Preview{ID: "preview"}, domain.ErrPreviewPending}, {&capabilityport.Preview{
		ID:    "sent",
		Given: true,
	}, nil}} {
		s, _ := recovered(t, written(stored()))
		slot := &lane{held: row.held}
		s.parts.Previews = slot
		if _, err := s.Remove(context.Background()); err != row.want {
			t.Fatal(row.held, err)
		}
		if len(slot.released) != 1 || slot.released[0] != row.held {
			t.Fatal(slot.released)
		}
	}
}
