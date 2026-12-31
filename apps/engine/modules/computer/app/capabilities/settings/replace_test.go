package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var scope = settings.Scope{ProfileID: "00000000-0000-4000-8000-00000000f00d", OwnerID: "owner"}

func replace(t *testing.T, s *Capability, command Replacing) *Replaced {
	t.Helper()
	command.Scope = scope
	result := s.Replace(context.Background(), command)
	return result
}

func pending() *settings.Pending {
	return &settings.Pending{OperationID: "00000000-0000-4000-8000-000000000021", ProfileID: scope.ProfileID, WorkspaceID: folderID,
		RelativePath: "a.md", ComputerGeneration: 1, BeforeSHA256: strings.Repeat("8", 64), SubmittedAt: "2026-10-04T09:00:00.000Z"}
}

func TestAnEditHoldsItsLeaseUntilItsSlotIsCleared(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, Replacing{Expected: slotFor(t, s), Next: pending(), Invalidate: true})
	if prepared.Publication != settings.DocumentCommitted || !prepared.Slot.Invalidated {
		t.Fatal(prepared.Publication)
	}
	if order := w.order(); order != "lease withdraw save publish" {
		t.Fatal(order)
	}
	cleared := replace(t, s, Replacing{Expected: prepared.Slot})
	if cleared.Publication != settings.DocumentCommitted || cleared.Slot.Pending != nil || w.order() != "save release" {
		t.Fatal(cleared.Publication)
	}
}

func TestWhatAReplacementAnswers(t *testing.T) {
	for name, row := range map[string]struct {
		fail  func(*world)
		want  settings.DocumentPublication
		order string
	}{
		"a held update": {func(w *world) { w.held = true }, settings.DocumentNotWritten, ""},
		"a lost lease":  {func(w *world) { w.invalid = true }, settings.DocumentNotWritten, "lease release"},
		"refused write": {func(w *world) { w.save = errPort }, settings.DocumentNotWritten, "lease withdraw release"},
		"lost write":    {func(w *world) { w.submit = errPort }, settings.DocumentUnknown, "lease withdraw save release"},
		"lost withdraw": {func(w *world) { w.withdraw = errPort }, settings.DocumentUnknown, "lease withdraw hold release"},
		"lost publish":  {func(w *world) { w.publish = errPort }, settings.DocumentUnknown, "lease withdraw save publish release"},
	} {
		s, w := open(t, verified(t))
		expected := slotFor(t, s)
		row.fail(w)
		got := replace(t, s, Replacing{Expected: expected, Next: pending(), Invalidate: true})
		if order := w.order(); got.Publication != row.want || order != row.order {
			t.Error(name, got.Publication, order)
		}
	}
}

// The acknowledgement was lost while the hold of the edit was ending: nothing
// may be acknowledged as committed afterwards.
func TestACutWhileAHoldEndsIsNotAcknowledged(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, Replacing{Expected: slotFor(t, s), Next: pending()})
	w.order()
	latched := w.latches()
	releasing := make(chan struct{})
	w.on = map[string]func(){"release": func() { close(releasing); <-latched }}
	answered := make(chan *Replaced)
	go func() {
		result := s.Replace(context.Background(), Replacing{Scope: scope, Expected: prepared.Slot})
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
	if got.Publication != settings.DocumentUnknown {
		t.Fatal("acknowledged after the loss", got.Publication)
	}
	if order := w.order(); order != "save release withdraw" {
		t.Fatal(order)
	}
}
