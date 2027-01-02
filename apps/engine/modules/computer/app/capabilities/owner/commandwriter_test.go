package owner

import (
	"testing"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
)

func TestCommandWriterIsTheLedgerAndItsJournal(t *testing.T) {
	o := composed(t)
	if writer := o.CommandWriter(); writer.Records != o.Capability || writer.Repository != o.Writes.Repository {
		t.Fatal("own writer", writer)
	}
	var absent *Capability
	if got := absent.CommandWriter(); got != (commandcap.Writer{}) {
		t.Fatal("an absent owner writes", got)
	}
}
