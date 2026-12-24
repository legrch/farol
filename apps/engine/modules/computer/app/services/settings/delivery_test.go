package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var scope = rules.Scope{ProfileID: "00000000-0000-4000-8000-00000000f00d", OwnerID: "owner"}

func slot(t *testing.T, s *Service) rules.Slot {
	t.Helper()
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	if err != nil || read.Status != "ok" {
		t.Fatal(read, err)
	}
	return read.Slot
}

func replace(t *testing.T, s *Service, command ReplaceCommand) *ReplaceResult {
	t.Helper()
	command.Scope = scope
	result, err := s.Replace(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func pending() *rules.Pending {
	return &rules.Pending{OperationID: "00000000-0000-4000-8000-000000000021", ProfileID: scope.ProfileID, WorkspaceID: folderID,
		RelativePath: "a.md", ComputerGeneration: 1, BeforeSHA256: strings.Repeat("8", 64), SubmittedAt: "2026-10-04T09:00:00.000Z"}
}

func TestAnEditHoldsItsLeaseUntilItsSlotIsCleared(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true})
	if prepared.Publication != repo.DocumentCommitted || !prepared.Slot.Invalidated {
		t.Fatal(prepared.Publication)
	}
	if order := w.order(); order != "lease withdraw save publish" {
		t.Fatal(order)
	}
	cleared := replace(t, s, ReplaceCommand{Expected: prepared.Slot})
	if cleared.Publication != repo.DocumentCommitted || cleared.Slot.Pending != nil || w.order() != "save release" {
		t.Fatal(cleared.Publication)
	}
}

func TestWhatAReplacementAnswers(t *testing.T) {
	for name, row := range map[string]struct {
		fail  func(*world)
		want  repo.DocumentPublication
		order string
	}{
		"a held update": {func(w *world) { w.held = true }, repo.DocumentNotWritten, ""},
		"a lost lease":  {func(w *world) { w.invalid = true }, repo.DocumentNotWritten, "lease release"},
		"refused write": {func(w *world) { w.save = errPort }, repo.DocumentNotWritten, "lease withdraw release"},
		"lost write":    {func(w *world) { w.submit = errPort }, repo.DocumentUnknown, "lease withdraw save release"},
		"lost withdraw": {func(w *world) { w.withdraw = errPort }, repo.DocumentUnknown, "lease withdraw hold release"},
		"lost publish":  {func(w *world) { w.publish = errPort }, repo.DocumentUnknown, "lease withdraw save publish release"},
	} {
		s, w := open(t, verified(t))
		expected := slot(t, s)
		row.fail(w)
		got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true})
		if order := w.order(); got.Publication != row.want || order != row.order {
			t.Error(name, got.Publication, order)
		}
	}
}

func TestReadAndCut(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(5))
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	if err != nil || read.Status != "unavailable" {
		t.Fatal("a file that moved on", read.Status, err)
	}
	cut, err := s.Cut(context.Background(), CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if cut, err = s.Cut(context.Background(), CutCommand{}); err != nil || w.order() != "withdraw" || !w.fenced.Load() {
		t.Fatal("one withdrawal", err)
	}
	if got := replace(t, s, ReplaceCommand{}); got.Publication != repo.DocumentUnknown {
		t.Fatal(got.Publication)
	}
}

// The acknowledgement was lost while the hold of the edit was ending: nothing
// may be acknowledged as committed afterwards.
func TestACutWhileAHoldEndsIsNotAcknowledged(t *testing.T) {
	s, w := open(t, verified(t))
	prepared := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending()})
	w.order()
	latched := w.latches()
	releasing := make(chan struct{})
	w.on = map[string]func(){"release": func() { close(releasing); <-latched }}
	answered := make(chan *ReplaceResult)
	go func() {
		result, _ := s.Replace(context.Background(), ReplaceCommand{Scope: scope, Expected: prepared.Slot})
		answered <- result
	}()
	<-releasing
	cut := make(chan struct{})
	go func() {
		defer close(cut)
		_, _ = s.Cut(context.Background(), CutCommand{})
	}()
	got := <-answered
	<-cut
	if got.Publication != repo.DocumentUnknown {
		t.Fatal("acknowledged after the loss", got.Publication)
	}
	if order := w.order(); order != "save release withdraw" {
		t.Fatal(order)
	}
}

// A writer marked lost keeps no document, however late the adoption comes.
func TestALostWriterAdoptsNothing(t *testing.T) {
	s, w := open(t, verified(t))
	current := w.file
	s.lose()
	s.adopt(current)
	if s.current() != nil {
		t.Fatal("a fenced writer adopted a document")
	}
}

// The deadline of a delivery ends inside its write. The withdrawal that the
// failure requires is made all the same, once, with a time limit of its own.
func TestAnEndedDeliveryStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	expected := slot(t, s)
	ctx, expire := context.WithCancel(context.Background())
	defer expire()
	w.on = map[string]func(){"saved": expire}
	got, err := s.Replace(ctx, ReplaceCommand{Scope: scope, Expected: expected, Next: pending()})
	if err != nil || got.Publication != repo.DocumentUnknown {
		t.Fatal(got, err)
	}
	if order := w.order(); order != "lease save withdraw release" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
	cut, err := s.Cut(ctx, CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if order := w.order(); order != "" {
		t.Fatal("asked again", order)
	}
}

func TestACutWhoseCallerHasGoneStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	cut, err := s.Cut(gone, CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if order := w.order(); order != "withdraw" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
}

func TestAReadCutWhileItLoadsAnswersNothing(t *testing.T) {
	s, w := open(t, verified(t))
	latched := w.latches()
	cut := make(chan struct{})
	w.on = map[string]func(){"load": func() {
		go func() {
			defer close(cut)
			_, _ = s.Cut(context.Background(), CutCommand{})
		}()
		<-latched
	}}
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	<-cut
	if err != nil || read.Status != "unavailable" {
		t.Fatal("a slot of a fenced writer", read.Status, err)
	}
}
