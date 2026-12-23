package task

import (
	"testing"

	"github.com/legrch/farol/modules/chat/domain/task"
)

func submit(s *Service) (*SubmitResult, error) {
	return s.Submit(ctx, SubmitCommand{ID: one, Facts: facts()})
}

func held(t *testing.T) (*Service, *effects) {
	t.Helper()
	s, e := started(t)
	prepared(t, s, attach(one))
	e.done = nil
	return s, e
}

func TestOneSendIsGranted(t *testing.T) {
	s, e := held(t)
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
	did(t, e, "verify", "intent")
	// A repeat finds the intent asked for: nothing is read or written.
	if got, err := submit(s); err != ErrUnconfirmed || got != nil {
		t.Fatal(got, err)
	}
	did(t, e)
}

// A task that expired, or whose facts or copies changed, gets no intent.
func TestATaskIsJudgedAgainAtItsSubmit(t *testing.T) {
	for code, change := range map[string]func(*effects, *SubmitCommand){
		"CHATGPT_ATTACHMENT_PREVIEW_EXPIRED":   func(e *effects, _ *SubmitCommand) { e.now = e.now.Add(task.Lifetime) },
		"CHATGPT_CONNECTION_NOT_VERIFIED":      func(_ *effects, c *SubmitCommand) { c.Facts.Settings.Account = "other" },
		"CHATGPT_ATTACHMENT_REFERENCE_MISSING": func(e *effects, _ *SubmitCommand) { e.fail["verify"] = task.ErrMissing },
	} {
		s, e := held(t)
		cmd := SubmitCommand{ID: one, Facts: facts()}
		change(e, &cmd)
		got, err := s.Submit(ctx, cmd)
		if err != nil || got.Granted || got.Verdict.Code != code || !got.Verdict.Drop {
			t.Fatal(code, got, err)
		}
		for _, done := range e.done {
			if done == "intent" {
				t.Fatal(code, "an intent was written")
			}
		}
	}
}

func TestATaskThatExpiresDuringItsPermitIsSent(t *testing.T) {
	s, e := held(t)
	e.meanwhile = func() { e.now = e.now.Add(task.Lifetime) }
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
	// Its copies are still there for the page, until the desktop gives it up.
	did(t, e, "verify", "intent")
}

func TestARefusedIntentLeavesThePreview(t *testing.T) {
	s, e := held(t)
	e.fail["intent"] = refusedStep
	if _, err := submit(s); err != refusedStep {
		t.Fatal(err)
	}
	did(t, e, "verify", "intent")
	e.fail["intent"] = nil
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
}

func TestAnIntentThatMayBeStoredIsNeverAskedAgain(t *testing.T) {
	for name, fail := range map[string]func(*effects){
		"unknown":     func(e *effects) { e.fail["intent"] = unknownStep },
		"not granted": func(e *effects) { e.granted = false },
	} {
		s, e := held(t)
		fail(e)
		if got, err := submit(s); err != ErrUnconfirmed || got != nil {
			t.Fatal(name, got, err)
		}
		did(t, e, "verify", "intent", "remove")
		if got, err := submit(s); err != nil || got.Granted || got.Verdict.Code != "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND" {
			t.Fatal(name, got, err)
		}
		did(t, e)
	}
}

func TestAReadOnlyTaskHasNoSubmit(t *testing.T) {
	s, e := started(t)
	prepared(t, s, readonly(one))
	if got, err := submit(s); err != nil || got.Granted {
		t.Fatal(got, err)
	}
	did(t, e)
}
