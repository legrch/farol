package profile

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func TestJournalIsTheOneOfTheLifetime(t *testing.T) {
	f := newFixture(t)
	if f.profile.Journal() != capability.ProfileJournal(f) {
		t.Fatal("another journal")
	}
}
