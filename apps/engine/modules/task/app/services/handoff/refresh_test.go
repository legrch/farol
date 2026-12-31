package handoff

import (
	"context"
	"testing"
)

func TestRunningObservationsKeepTheJournalRevision(t *testing.T) {
	e := start(t)
	id := e.created("op")
	before, err := e.Store.Read(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s := e.status(id)
		if !s.Observed || s.Row.Revision != before.Revision || !s.Capabilities.Message {
			t.Fatal(s)
		}
	}
}
