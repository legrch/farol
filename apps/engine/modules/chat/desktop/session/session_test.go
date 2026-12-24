package session

import (
	"context"
	"errors"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
)

type closer struct {
	commands []app.CloseCommand
	err      error
}

func (c *closer) Close(_ context.Context, cmd app.CloseCommand) (*app.CloseResult, error) {
	c.commands = append(c.commands, cmd)
	if c.err != nil {
		return nil, c.err
	}
	return &app.CloseResult{}, nil
}

func TestMethodsKeepTheCloseConcurrent(t *testing.T) {
	methods := Methods(&closer{}, false)
	if len(methods) != 2 || methods["core.fresh.status"].Concurrent || !methods["core.fresh.close"].Concurrent {
		t.Fatal("fresh routes", methods)
	}
}

type claim struct {
	checks int
	err    error
}

func (c *claim) Verify() error { c.checks++; return c.err }

func TestAdmittedNeedsAnOpenLifetimeAndAVerifiedClaim(t *testing.T) {
	closed, held := false, &claim{}
	admitted := Admitted(func() bool { return closed }, held)
	if held.checks != 0 || !admitted() || held.checks != 1 {
		t.Fatal("open session", held.checks)
	}
	held.err = errors.New("claim lost")
	if admitted() {
		t.Fatal("lost claim admitted")
	}
	held.err, closed = nil, true
	if admitted() || held.checks != 2 {
		t.Fatal("closed lifetime admitted or asked for its claim", held.checks)
	}
}

func TestUnconfirmedIsUnknown(t *testing.T) {
	out := Unconfirmed()
	if out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" || out.Data != nil {
		t.Fatal(out)
	}
}
