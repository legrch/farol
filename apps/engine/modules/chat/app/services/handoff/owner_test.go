package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// The positional ports carry exactly the operation's value, and no value of any
// kind with a refusal.
func TestOpenedOwnerAnswersTheRecoveryPortsFromTheOperations(t *testing.T) {
	ctx := context.Background()
	if owner, err := (Opener{}).Open(nil); owner != nil || err != Invalid {
		t.Fatal("a missing store opened an owner", owner, err)
	}
	m := &memoryStore{}
	owner, err := (Opener{}).Open(m)
	if err != nil || owner == nil {
		t.Fatal("an open store refused", err)
	}
	b := binding()
	if p, err := owner.Capture(ctx, b, "handoff-1", nil); p != nil || err != Invalid || m.calls != 0 {
		t.Fatal("a capture without an origin published", p, err)
	}
	p, err := owner.Capture(ctx, b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
	if err != nil || p == nil || *p != m.head.Record.Publication {
		t.Fatal("capture lost its publication", p, err)
	}
	crossed := *p
	crossed.HandoffID = "handoff-2"
	if digest, err := owner.Acknowledge(ctx, handoff.ACK{Publication: crossed}); digest != ([32]byte{}) || err != Refused {
		t.Fatal("a crossed ACK returned a digest", digest, err)
	}
	if digest, err := owner.Acknowledge(ctx, handoff.ACK{Publication: *p}); err != nil || digest != m.head.Digest || m.head.Record.Stage != handoff.Acknowledged {
		t.Fatal("the ACK head digest was not returned", digest, err)
	}
}
