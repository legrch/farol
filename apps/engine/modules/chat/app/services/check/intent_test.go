package check

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
)

func TestOneSendIsPermitted(t *testing.T) {
	s, e := begun(t)
	if got, err := s.Intent(ctx, IntentCommand{ID: other}); got != nil || err != ErrUnavailable {
		t.Fatal(got, err)
	}
	did(t, e)
	if got, err := s.Intent(ctx, IntentCommand{ID: one}); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
	did(t, e, "intent")
	// The Send may be on its way: a repeat asks nothing and permits nothing.
	if got, err := s.Intent(ctx, IntentCommand{ID: one}); err != nil || got.Granted {
		t.Fatal(got, err)
	}
	did(t, e)
}

func TestAnIntentThatMayBeStoredPermitsNothingAndKeepsNothing(t *testing.T) {
	for name, set := range map[string]func(*effects){
		"lost":      func(e *effects) { e.fail["intent"] = unknown },
		"another's": func(e *effects) { e.ungiven = true },
	} {
		s, e := begun(t)
		set(e)
		if got, _ := s.Intent(ctx, IntentCommand{ID: one}); got != nil && got.Granted {
			t.Fatal(name, got)
		}
		did(t, e, "intent")
		e.fail, e.ungiven = map[string]error{}, false
		if got, err := s.Intent(ctx, IntentCommand{ID: one}); got != nil || err != ErrUnconfirmed {
			t.Fatal(name, got, err)
		}
		if got, err := s.Finish(ctx, FinishCommand{ID: one}); got != nil || err != ErrUnconfirmed {
			t.Fatal(name, got, err)
		}
		if err := begin(s, other); err != ErrUnavailable {
			t.Fatal(name, err)
		}
		did(t, e)
	}
}

// The Send goes over the connection the check began with, or not at all. The
// check still ends, as one that sent nothing.
func TestNoSendIsPermittedOverAnotherConnection(t *testing.T) {
	cause := failure.New(failure.Refused, "CONNECTION_CHECK_RUNTIME_NOT_RUNNING")
	for name, row := range map[string]struct {
		set  func(*effects)
		want error
	}{
		"stopped":          {func(e *effects) { e.over, e.cause = peer.Connection{}, cause }, cause},
		"started again":    {func(e *effects) { e.over.Runtime = "next" }, ErrChanged},
		"another app":      {func(e *effects) { e.over.App = "Another" }, ErrChanged},
		"another tunnel":   {func(e *effects) { e.over.Connector++ }, ErrChanged},
		"another Computer": {func(e *effects) { e.over.Computer++ }, ErrChanged},
	} {
		t.Run(name, func(t *testing.T) {
			s, e := begun(t)
			row.set(e)
			if got, err := s.Intent(ctx, IntentCommand{ID: one}); got != nil || err != row.want {
				t.Fatal(got, err)
			}
			did(t, e)
			kept, err := s.Finish(ctx, FinishCommand{ID: one, Page: stopped, IntentRefused: true})
			if err != nil || e.intended || kept.Cause != row.want.(*failure.Error).Code() {
				t.Fatal(err, e.intended)
			}
			did(t, e, "retain")
			e.over, e.cause = running, nil
			if err := begin(s, other); err != nil {
				t.Fatal(err)
			}
		})
	}
}
