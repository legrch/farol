package process

import (
	"context"
	"testing"
)

// inputChild is the child double with an input of its own.
type inputChild struct {
	*child
}

func (inputChild) Input(context.Context, string, bool) error { return nil }

func TestInputIsOfferedOnlyWhileTheCommandTakesIt(t *testing.T) {
	for _, state := range []string{"running", "plain-child", "other-handle", "cancel-attempted", "uncertain", "completed", "terminal", "expired"} {
		t.Run(state, func(t *testing.T) {
			s, c, e, _, p := setup(t)
			start(t, s)
			if state != "plain-child" {
				s.child = inputChild{p.child}
			}
			handle := "owned-child"
			switch state {
			case "other-handle":
				handle = "replacement"
			case "cancel-attempted":
				s.cancelAttempted = true
			case "uncertain":
				s.uncertain = true
			case "completed":
				s.completed = true
			case "terminal":
				s.terminal = true
			case "expired":
				c.now = e.deadline
			}
			out, err := s.Input(context.Background(), handle)
			if state == "running" {
				if err != nil || out == nil {
					t.Fatal("input of a running command refused", err)
				}
			} else if out != nil || err == nil {
				t.Fatal("input offered", out, err)
			}
		})
	}
}
