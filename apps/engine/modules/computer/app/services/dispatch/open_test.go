package dispatch

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/fake"
)

var errStep = failure.New(failure.Unavailable, "step")

func (e members) Open(context.Context, connector.Endpoint) (client.Member, error) {
	if e.fails == "open" {
		return nil, errStep
	}
	return e.member, nil
}

func (e tools) Open(_ context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	if e.fails == "tools" {
		return nil, nil, errStep
	}
	e.session = session
	return e, func(context.Context) { e.settled++ }, nil
}

func opening(t *testing.T, fails string) (*entry, *fake.Timers, *Service) {
	t.Helper()
	e := &entry{fails: fails, member: &member{observed: make(chan error, 4), requests: make(chan request), done: make(chan struct{})}}
	timers := &fake.Timers{}
	service, err := New(Dependencies{Entry: members{e}, Tools: tools{e}, Timers: timers, WithTimeout: context.WithTimeout})
	if err != nil {
		t.Fatal(err)
	}
	return e, timers, service
}

func TestAFailedStartLeavesNothingBehind(t *testing.T) {
	for _, c := range []struct {
		fails        string
		closed, left int
	}{{"load", 0, 0}, {"open", 0, 0}, {"join", 1, 0}, {"tools", 1, 1}} {
		t.Run(c.fails, func(t *testing.T) {
			e, _, service := opening(t, c.fails)
			if c.fails == "join" {
				e.join = errStep
			}
			if _, err := service.Open(context.Background(), OpenCommand{}); !errors.Is(err, errStep) {
				t.Fatal(err)
			}
			if e.closed != c.closed || len(e.left) != c.left || slices.Contains(e.left, true) {
				t.Fatal(e.closed, e.left)
			}
		})
	}
}
