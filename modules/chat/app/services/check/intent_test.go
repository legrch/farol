package check

import "testing"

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
