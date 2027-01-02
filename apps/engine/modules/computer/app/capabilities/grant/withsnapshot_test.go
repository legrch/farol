package grant

import (
	"context"
	"slices"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestWithSnapshotAsksTheStore(t *testing.T) {
	s := publishedStore()
	var seen *authority.Participant
	if err := over(t, s).WithSnapshot(context.Background(), repoport.WithSnapshotParams{
		ParticipantID: "main",
		Inspect:       func(v authority.Snapshot) error { seen = v.Participant; return nil },
	}); err != nil {
		t.Fatal(err)
	}
	if seen != s.live || !slices.Equal(s.calls, []string{"snapshot"}) {
		t.Fatal("changed read", seen, s.calls)
	}
}
