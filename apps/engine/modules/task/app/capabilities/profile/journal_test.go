package profile

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

func TestJournalIsTheOneOfTheLifetime(t *testing.T) {
	f := newFixture(t)
	if f.profile.Journal() != repo.ProfileJournal(f) {
		t.Fatal("another journal")
	}
}
