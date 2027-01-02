package ledger

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// A fresh start keeps the earlier run's journal closed. The owner's reset still
// ends what may have been sent, once, and leaves a preview alone.
func TestDismissEndsAnUnsettledOperationAlsoOnAClosedJournal(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	held := d.file()
	if dismissResult, err := first.Dismiss(background); err != nil || dismissResult.Dismissed != "" || d.file() != held {
		t.Fatal("a preview was dismissed", err)
	}
	must(t, intent(first, one))

	s, _ := d.process()
	_, err := s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     true,
		Partition: "",
	})
	must(t, err)
	if err := acknowledge(s, one); err == nil {
		t.Fatal("the journal of a fresh start took a change")
	}
	dismissResult, err := s.Dismiss(background)
	must(t, err)
	record, dismissed := dismissResult.Record, dismissResult.Dismissed
	if dismissed != one || record.Phase != operation.Acknowledged || record.Result.Code != operation.Interrupted {
		t.Fatal(record)
	}
	kept := d.file()
	dismissResult, err = s.Dismiss(background)
	must(t, err)
	again, dismissed := dismissResult.Record, dismissResult.Dismissed
	if dismissed != "" || again.Phase != operation.Acknowledged || d.file() != kept {
		t.Fatal(again)
	}
}

func TestDismissOfNothingWritesNothing(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	if _, err := s.Dismiss(background); err != nil || d.file() != "" {
		t.Fatal(err, d.file())
	}
}
