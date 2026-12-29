package custody

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheConnectionIsAnsweredByTheKeyOwner(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	secret := connector.NewSecret(otherKey)
	answer := Connection{Custody: s}.Configure(ctx, capability.KeyChange{TunnelID: tunnel, Key: &secret, Binding: connector.KeyBinding{Revision: 7, ComputerID: f.document.Text("computer.computerId")}})
	if answer.Status != connector.RecordDone || answer.Revision != 9 || answer.Code != "" || answer.Recovery != nil || f.reserved != 0 {
		t.Fatalf("%+v %d", answer, f.reserved)
	}
	// What the change left can still be settled, and is answered with it.
	s, f = service(t)
	f.answers["complete"] = connector.RecordRefused
	answer = Connection{Custody: s}.Configure(ctx, capability.KeyChange{TunnelID: tunnel, Key: &secret, Binding: connector.KeyBinding{Revision: 7, ComputerID: f.document.Text("computer.computerId")}})
	if answer.Status != connector.RecordUnknown || answer.Code != "SETTINGS_WRITE_FAILED" || answer.Recovery == nil || *answer.Recovery.TunnelID != tunnel {
		t.Fatalf("%+v", answer)
	}
}

func TestAReplacementAfterARetainedReleaseAnswersItsPublication(t *testing.T) {
	s, f := service(t)
	key := connector.NewSecret(otherKey)
	change := capability.KeyChange{TunnelID: tunnel, Key: &key, Binding: connector.KeyBinding{Revision: 7, ComputerID: f.document.Text("computer.computerId")}}
	f.storeErr, f.answers["release"] = repo.CredentialKept, connector.RecordUnknown
	owner := Connection{Custody: s}
	lost := owner.Configure(t.Context(), change)
	if lost.Recovery == nil {
		t.Fatal(lost)
	}
	delete(f.answers, "release")
	f.storeErr = nil
	change.Recovery = lost.Recovery
	change.Binding.Revision = lost.Recovery.Revision
	got := owner.Configure(t.Context(), change)
	if got.Status != Done || got.Revision != 11 || got.Revision != f.document.Count("revision") || fenced(f) {
		t.Fatal(got, f.calls)
	}
}
