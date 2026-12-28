package custody

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheConnectionIsAnsweredByTheKeyOwner(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	secret := connector.NewSecret(otherKey)
	answer := Connection{Custody: s}.Configure(ctx, capability.KeyChange{TunnelID: tunnel, Key: &secret})
	if answer.Status != capability.RecordDone || answer.Code != "" || answer.Recovery != nil || f.reserved != 0 {
		t.Fatalf("%+v %d", answer, f.reserved)
	}
	// What the change left can still be settled, and is answered with it.
	s, f = service(t)
	f.answers["complete"] = capability.RecordRefused
	answer = Connection{Custody: s}.Configure(ctx, capability.KeyChange{TunnelID: tunnel, Key: &secret})
	if answer.Status != capability.RecordUnknown || answer.Code != "SETTINGS_WRITE_FAILED" || answer.Recovery == nil || *answer.Recovery.TunnelID != tunnel {
		t.Fatalf("%+v", answer)
	}
}
