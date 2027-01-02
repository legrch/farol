package root

import (
	"context"
	"errors"
	"slices"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestWithSnapshotReadsTheParticipantFromTheJournal(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	refused := errors.New("refused")
	err := c.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
		ParticipantID: "participant",
		Inspect:       func(authority.Snapshot) error { return refused },
	})
	if err != refused || !slices.Equal(f.journal.read, []string{"participant"}) {
		t.Fatal(err, f.journal.read)
	}
}
