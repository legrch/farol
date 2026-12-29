package start_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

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
		tunnel              tunnel.State
		starts              starts
		running, unresolved bool
	}{
		"neither":              {},
		"tunnel runs":          {tunnel: tunnel.State{Running: true}, running: true},
		"tunnel does not know": {tunnel: tunnel.State{Unresolved: true}, unresolved: true},
		"a lost start":         {starts: starts{state: start.StateResult{Unresolved: true}}, unresolved: true},
		"no answer":            {starts: starts{err: errors.New("lost")}, unresolved: true},
	} {
		left := errors.New("a client was left")
		process := start.Process{Tunnel: func() tunnel.State { return held.tunnel }, Starts: held.starts, Left: func(context.Context) error { return left }}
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
// it.
func TestAClientThatEndedStillRuns(t *testing.T) {
	for name, state := range map[string]tunnel.State{
		"a known end":       {Running: true, Exit: &tunnel.Exit{Exited: true}},
		"an end nobody saw": {Running: true, Exit: &tunnel.Exit{}},
	} {
		process := start.Process{Tunnel: func() tunnel.State { return state }}
		if !process.Running(context.Background()) {
			t.Error(name)
		}
	}
}
