package operation_test

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestAcknowledgeAndDiscardEndAnOperation(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, shared, one))
	discarded, err := s.Discard(background, service.DiscardCommand{ID: one})
	must(t, err)
	if discarded.Record.Phase != operation.Acknowledged || discarded.Record.HasResult {
		t.Fatal(discarded.Record)
	}
	must(t, prepare(s, shared, other))
	must(t, intent(s, shared, other))
	must(t, retain(s, shared, other))
	done, err := s.Acknowledge(background, service.AcknowledgeCommand{ID: other})
	must(t, err)
	if done.Record.Phase != operation.Acknowledged || !done.Record.HasResult || done.Record.Obligation() != operation.NoObligation {
		t.Fatal(done.Record)
	}
}

// A fresh start keeps the earlier run's journal closed. The owner's reset still
// ends what may have been sent, once, and leaves a preview alone.
func TestDismissEndsAnUnsettledOperationAlsoOnAClosedJournal(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, shared, one))
	held := d.file(shared)
	if kept, err := first.Dismiss(background, service.DismissCommand{}); err != nil || kept.Dismissed != "" || d.file(shared) != held {
		t.Fatal("a preview was dismissed", err)
	}
	must(t, intent(first, shared, one))

	s, _ := d.process()
	_, err := s.Recover(background, service.RecoverCommand{Fresh: true})
	must(t, err)
	if err := acknowledge(s, shared, one); err == nil {
		t.Fatal("the journal of a fresh start took a change")
	}
	dismissed, err := s.Dismiss(background, service.DismissCommand{})
	must(t, err)
	if dismissed.Dismissed != one || dismissed.Record.Phase != operation.Acknowledged || dismissed.Record.Result.Code != operation.Interrupted {
		t.Fatal(dismissed.Record)
	}
	kept := d.file(shared)
	again, err := s.Dismiss(background, service.DismissCommand{})
	must(t, err)
	if again.Dismissed != "" || again.Record.Phase != operation.Acknowledged || d.file(shared) != kept {
		t.Fatal(again.Record)
	}
}

func TestDismissOfNothingWritesNothing(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	if _, err := s.Dismiss(background, service.DismissCommand{}); err != nil || d.file(shared) != "" {
		t.Fatal(err, d.file(shared))
	}
}
