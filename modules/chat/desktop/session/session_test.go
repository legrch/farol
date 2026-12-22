package session

import (
	"context"
	"testing"

	app "github.com/legrch/farol/modules/chat/app/services/session"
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

func TestUnconfirmedIsUnknown(t *testing.T) {
	out := Unconfirmed()
	if out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" || out.Data != nil {
		t.Fatal(out)
	}
}
