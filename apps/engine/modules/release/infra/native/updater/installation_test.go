package updater

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// unheldAdmission is a writer admission whose scope never acquired the update
// lock: the journal owner must refuse it.
type unheldAdmission struct{}

func (unheldAdmission) JournalGate() release.StateGate { return nil }
func (unheldAdmission) ReverifyJournal(context.Context, release.Operation, release.JournalDirectory) error {
	return release.JournalUnproven
}
func (unheldAdmission) JournalUnknown(release.Operation) bool  { return true }
func (unheldAdmission) RetainJournalUnknown(release.Operation) {}

// Every effect needs this package's own borrowed route set; the journal owner
// refuses an admission without update custody, and nothing is returned beside
// a refusal.
func TestInstallationRefusesUnadmittedOwners(t *testing.T) {
	ctx := context.Background()
	operation := release.Operation{ID: strings.Repeat("1", 32)}
	refused := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "release_closed_helper_refused_or_unknown") {
			t.Fatalf("%s: accepted (%v)", name, err)
		}
	}
	called := false
	refused("observe", Installation{}.Observe(ctx, client.UpdaterObservation{Files: foreignFiles{}}, func(client.HelperInstallationObservation) error { called = true; return nil }))
	rejection, err := Installation{}.OpenRejection(ctx, foreignFiles{}, release.JournalDirectory{}, operation, unheldAdmission{}, time.Now().Add(time.Second))
	refused("rejection", err)
	refused("install", Installation{}.Install(ctx, client.UpdaterConfig{Files: foreignFiles{}}, func(client.UpdaterRuntime) error { called = true; return nil }))
	if called || rejection != nil {
		t.Fatal("an unadmitted owner reached its callback or opened")
	}
	repository, err := Installation{}.OpenJournal(ctx, t.TempDir(), operation, unheldAdmission{})
	if repository != nil || !errors.Is(err, release.JournalInvalid) {
		t.Fatal("journal without update custody accepted", repository, err)
	}
}
