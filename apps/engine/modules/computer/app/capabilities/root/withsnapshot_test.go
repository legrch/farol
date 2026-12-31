package root

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
)

func TestWithSnapshotReadsTheParticipantFromTheJournal(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	refused := errors.New("refused")
	err := c.WithSnapshot(context.Background(), "participant", func(port.AccessSnapshot) error { return refused })
	if err != refused || !slices.Equal(f.journal.read, []string{"participant"}) {
		t.Fatal(err, f.journal.read)
	}
}
