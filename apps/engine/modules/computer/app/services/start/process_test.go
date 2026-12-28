package start_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	start "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
)

// starts answers its own state, or that it cannot.
type starts struct {
	state start.StateResult
	err   error
}

func (s starts) State(context.Context, start.StateQuery) (*start.StateResult, error) {
	return &s.state, s.err
}

func TestTheProcessIsWhatItsOwnersHold(t *testing.T) {
	for name, held := range map[string]struct {
		tunnel              client.TunnelState
		starts              starts
		running, unresolved bool
	}{
		"neither":              {},
		"tunnel runs":          {tunnel: client.TunnelState{Running: true}, running: true},
		"tunnel does not know": {tunnel: client.TunnelState{Unresolved: true}, unresolved: true},
		"a lost start":         {starts: starts{state: start.StateResult{Unresolved: true}}, unresolved: true},
		"no answer":            {starts: starts{err: errors.New("lost")}, unresolved: true},
	} {
		left := errors.New("a client was left")
		process := start.Process{Tunnel: func() client.TunnelState { return held.tunnel }, Starts: held.starts, Left: func(context.Context) error { return left }}
		if process.Absent(context.Background()) || (start.Process{Tunnel: process.Tunnel, Starts: held.starts}).Absent(context.Background()) {
			t.Fatal(name, "says that no client was left")
		}
		left = nil
		if process.Absent(context.Background()) != (!held.running && !held.unresolved) {
			t.Fatal(name, "of the absence")
		}
		if process.Running(context.Background()) != held.running || process.Unresolved(context.Background()) != held.unresolved {
			t.Fatal(name)
		}
	}
}

// A client that ended still runs for the owner of its starts, which has to settle
// it, and carries no check.
func TestAClientThatEndedServesNothing(t *testing.T) {
	for name, held := range map[string]struct {
		tunnel           client.TunnelState
		serving, running bool
	}{
		"no client":         {},
		"a running client":  {client.TunnelState{Running: true}, true, true},
		"a known end":       {client.TunnelState{Running: true, Exit: &client.TunnelExit{Exited: true}}, false, true},
		"an end nobody saw": {client.TunnelState{Running: true, Exit: &client.TunnelExit{}}, false, true},
	} {
		process := start.Process{Tunnel: func() client.TunnelState { return held.tunnel }}
		if process.Serving(context.Background()) != held.serving || process.Running(context.Background()) != held.running {
			t.Error(name)
		}
	}
}

func TestAnEndNobodySawIsUnconfirmed(t *testing.T) {
	for name, held := range map[string]struct {
		tunnel client.TunnelState
		starts starts
		want   bool
	}{
		"no client":            {},
		"a running client":     {tunnel: client.TunnelState{Running: true}},
		"a known end":          {tunnel: client.TunnelState{Running: true, Exit: &client.TunnelExit{Exited: true, Signal: "SIGKILL"}}},
		"an end nobody saw":    {tunnel: client.TunnelState{Running: true, Exit: &client.TunnelExit{}}, want: true},
		"tunnel does not know": {tunnel: client.TunnelState{Unresolved: true}, want: true},
		"a lost start":         {starts: starts{state: start.StateResult{Unresolved: true}}, want: true},
		"no answer":            {starts: starts{err: errors.New("lost")}, want: true},
	} {
		process := start.Process{Tunnel: func() client.TunnelState { return held.tunnel }, Starts: held.starts}
		if got := process.Unconfirmed(context.Background()); got != held.want {
			t.Error(name, got)
		}
	}
}
