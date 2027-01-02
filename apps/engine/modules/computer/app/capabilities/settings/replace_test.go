package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var scope = settings.Scope{
	ProfileID: "00000000-0000-4000-8000-00000000f00d",
	OwnerID:   "owner",
}

func replace(t *testing.T, s *Capability, command Replacing) *Replaced {
	t.Helper()
	command.Scope = scope
	result := s.Replace(context.Background(), command)
	return result
}

func pending() *delivery.Pending {
	return &delivery.Pending{
		Backend:            delivery.Backend,
		OperationID:        "00000000-0000-4000-8000-000000000021",
		ProfileID:          scope.ProfileID,
		WorkspaceID:        folderID,
		RelativePath:       "a.md",
		ComputerGeneration: 1,
		BeforeSHA256:       strings.Repeat("8", 64),
		SubmittedAt:        "2026-10-04T09:00:00.000Z",
	}
}

func TestAnEditHoldsItsLeaseUntilItsSlotIsCleared(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, Replacing{
		Expected:   slotFor(t, s),
		Next:       pending(),
		Invalidate: true,
	})
	if prepared.Written != document.Committed || !prepared.Snapshot.VerificationInvalidated {
		t.Fatal(prepared.Written)
	}
	if order := w.order(); order != "lease withdraw save publish" {
		t.Fatal(order)
	}
	cleared := replace(t, s, Replacing{Expected: prepared.Snapshot})
	if cleared.Written != document.Committed || cleared.Snapshot.Pending != nil || w.order() != "save release" {
		t.Fatal(cleared.Written)
	}
}

func TestWhatAReplacementAnswers(t *testing.T) {
	for name, row := range map[string]struct {
		fail  func(*world)
		want  document.Written
		order string
	}{
		"a held update": {func(w *world) { w.held = true }, document.NotWritten, ""},
		"a lost lease":  {func(w *world) { w.invalid = true }, document.NotWritten, "lease release"},
		"refused write": {func(w *world) { w.save = errPort }, document.NotWritten, "lease withdraw release"},
		"lost write":    {func(w *world) { w.submit = errPort }, document.Unknown, "lease withdraw save release"},
		"lost withdraw": {func(w *world) { w.withdraw = errPort }, document.Unknown, "lease withdraw hold release"},
		"lost publish":  {func(w *world) { w.publish = errPort }, document.Unknown, "lease withdraw save publish release"},
	} {
		s, w := open(t, verified(t))
		expected := slotFor(t, s)
		row.fail(w)
		got := replace(t, s, Replacing{
			Expected:   expected,
			Next:       pending(),
			Invalidate: true,
		})
		if order := w.order(); got.Written != row.want || order != row.order {
			t.Error(name, got.Written, order)
		}
	}
}

// The acknowledgement was lost while the hold of the edit was ending: nothing
// may be acknowledged as committed afterwards.
func TestACutWhileAHoldEndsIsNotAcknowledged(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, Replacing{
		Expected: slotFor(t, s),
		Next:     pending(),
	})
	w.order()
	latched := w.latches()
	releasing := make(chan struct{})
	w.on = map[string]func(){"release": func() { close(releasing); <-latched }}
	answered := make(chan *Replaced)
	go func() {
		result := s.Replace(context.Background(), Replacing{
			Scope:    scope,
			Expected: prepared.Snapshot,
		})
		answered <- result
	}()
	<-releasing
	cut := make(chan struct{})
	go func() {
		defer close(cut)
		s.Cut(context.Background())
	}()
	got := <-answered
	<-cut
	if got.Written != document.Unknown {
		t.Fatal("acknowledged after the loss", got.Written)
	}
	if order := w.order(); order != "save release withdraw" {
		t.Fatal(order)
	}
}
