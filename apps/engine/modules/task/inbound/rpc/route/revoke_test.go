package route

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
)

func TestAFailureOfTheOwnerIsNoAnswer(t *testing.T) {
	broken := errors.New("broken")
	s := &served{owner: owner{err: broken}}
	if got, err := s.call(t, "task.codex.route.revoke", "one", `{}`); got != nil || !errors.Is(err, broken) {
		t.Fatalf("%+v %v", got, err)
	}
}

// A caller that left approves nothing, and its operation ID stays spent.
func TestACallerThatLeftIsNotServed(t *testing.T) {
	s := &served{left: true, owner: owner{outcome: route.Outcome{Status: route.Done}}}
	if got, err := s.call(t, "task.codex.route.revoke", "one", `{}`); got != nil || !errors.Is(err, context.Canceled) || s.revoked != 0 || !s.spent["one"] {
		t.Fatalf("%+v %v, %d revokes", got, err, s.revoked)
	}
}
