package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// A fresh start keeps the earlier run's journal closed. The owner's reset still
// ends what may have been sent, once, and leaves a preview alone.
func TestDismissEndsAnUnsettledOperationAlsoOnAClosedJournal(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	held := d.file()
	if _, given, err := first.Dismiss(background); err != nil || given != "" || d.file() != held {
		t.Fatal("a preview was dismissed", err)
	}
	must(t, intent(first, one))

	s, _ := d.process()
	_, err := s.Recover(background, true, "")
	must(t, err)
	if err := acknowledge(s, one); err == nil {
		t.Fatal("the journal of a fresh start took a change")
	}
	record, dismissed, err := s.Dismiss(background)
	must(t, err)
	if dismissed != one || record.Phase != operation.Acknowledged || record.Result.Code != operation.Interrupted {
		t.Fatal(record)
	}
	kept := d.file()
	again, dismissed, err := s.Dismiss(background)
	must(t, err)
	if dismissed != "" || again.Phase != operation.Acknowledged || d.file() != kept {
		t.Fatal(again)
	}
}

func TestDismissOfNothingWritesNothing(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	if _, _, err := s.Dismiss(background); err != nil || d.file() != "" {
		t.Fatal(err, d.file())
	}
}
