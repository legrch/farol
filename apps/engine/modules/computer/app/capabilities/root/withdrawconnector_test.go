package root

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestWithdrawConnectorRevokesInTheJournal(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	// The journal is read when asked.
	f.journal = &journal{err: errors.New("unsettled")}
	if err := c.WithdrawConnector(context.Background(), "participant"); err != f.journal.err || !slices.Equal(f.journal.withdrawn, []string{"participant"}) {
		t.Fatal(err, f.journal.withdrawn)
	}
}
