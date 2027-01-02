package custody

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAKeyChangeOutlivesItsCaller(t *testing.T) {
	s, f := composed(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.beforeStore = cancel
	secret := connector.NewSecret(otherKey)
	want(t, s.Change(ctx, asked(tunnel, &secret, nil)), connector.RecordDone, "")
}

// The authority's reservation is asked before anything of the key, held through
// the change and released after it; a refusal is the answer and touches
// nothing.
func TestAKeyChangeHoldsTheAuthority(t *testing.T) {
	s, f := composed(t)
	command := capabilityport.ChangeParams{TunnelID: "tunnel_fixture"}
	f.refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	out := s.Change(context.Background(), command)
	if out.Status != connector.RecordRefused || out.Code != f.refusal || len(f.calls) != 0 {
		t.Fatal(out, f.calls)
	}
	f.refusal = ""
	during := 0
	f.beforeStore = func() { during = f.reserved }
	secret := connector.NewSecret(firstKey)
	command.Key = &secret
	if out = s.Change(context.Background(), command); out.Status != connector.RecordDone || during != 1 || f.reserved != 0 {
		t.Fatal(out, during, f.reserved)
	}
}
