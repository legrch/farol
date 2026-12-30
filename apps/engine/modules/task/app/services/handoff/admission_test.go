package handoff

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.bytes()
	if out, err := forCaller(e.Service, allowed).Create(ctx, creating("op")); err == nil || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}

func TestUnboundProjectDisclosesNothing(t *testing.T) {
	e := start(t)
	e.project = nil
	call := forCaller(e.Service, allowed)
	if out, err := call.List(context.Background(), ListQuery{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}
