package operation_test

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// A fresh start keeps the earlier run's journal closed. The owner's reset still
// ends what may have been sent, once, and leaves a preview alone.
func TestDismissEndsAnUnsettledOperationAlsoOnAClosedJournal(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	held := d.file()
	if kept, err := first.Dismiss(background, service.DismissCommand{}); err != nil || kept.Dismissed != "" || d.file() != held {
		t.Fatal("a preview was dismissed", err)
	}
	must(t, intent(first, one))

	s, _ := d.process()
	_, err := s.Recover(background, service.RecoverCommand{Fresh: true})
	must(t, err)
	if err := acknowledge(s, one); err == nil {
		t.Fatal("the journal of a fresh start took a change")
	}
	dismissed, err := s.Dismiss(background, service.DismissCommand{})
	must(t, err)
	if dismissed.Dismissed != one || dismissed.Record.Phase != operation.Acknowledged || dismissed.Record.Result.Code != operation.Interrupted {
		t.Fatal(dismissed.Record)
	}
	kept := d.file()
	again, err := s.Dismiss(background, service.DismissCommand{})
	must(t, err)
	if again.Dismissed != "" || again.Record.Phase != operation.Acknowledged || d.file() != kept {
		t.Fatal(again.Record)
	}
}

func TestDismissOfNothingWritesNothing(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	if _, err := s.Dismiss(background, service.DismissCommand{}); err != nil || d.file() != "" {
		t.Fatal(err, d.file())
	}
}
