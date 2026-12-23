package custody

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
)

func TestAKeyChangeNeedsTheDesktopsReservation(t *testing.T) {
	for name, held := range map[string]context.Context{
		"no request fact": context.Background(),
		"not reserved":    with(context.Background(), facts{running: true}),
	} {
		release, refusal := Reservation{}.ReserveKeyChange(held)
		if release != nil || refusal.Status != capability.RecordRefused || refusal.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
			t.Fatal(name, refusal)
		}
	}
	release, refusal := Reservation{}.ReserveKeyChange(with(context.Background(), facts{reserved: true}))
	if release == nil || refusal != (capability.Recorded{}) {
		t.Fatal(refusal)
	}
	release()
}

func TestEitherSideHoldsTheConnectorProcess(t *testing.T) {
	for name, held := range map[string]struct {
		asked               facts
		tunnel              client.TunnelState
		running, unresolved bool
	}{
		"neither":                {},
		"desktop runs":           {asked: facts{running: true}, running: true},
		"tunnel runs":            {tunnel: client.TunnelState{Running: true}, running: true},
		"desktop lost an answer": {asked: facts{unresolved: true}, unresolved: true},
		"tunnel does not know":   {tunnel: client.TunnelState{Unresolved: true}, unresolved: true},
	} {
		process := Process{Tunnel: func() client.TunnelState { return held.tunnel }}
		ctx := with(context.Background(), held.asked)
		if process.Running(ctx) != held.running || process.Unresolved(ctx) != held.unresolved {
			t.Fatal(name)
		}
	}
}
