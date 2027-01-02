package profile

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func TestJournalIsTheOneOfTheLifetime(t *testing.T) {
	f := newFixture(t)
	if f.profile.Journal() != capabilityport.ProfileJournal(f) {
		t.Fatal("another journal")
	}
}
