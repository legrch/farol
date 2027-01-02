package prepared

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// asked is what one submit asks with.
type asked struct {
	ID    string
	Facts task.Facts
	Saved bool
}

func submit(s *Capability) (*capabilityport.PreparedSubmission, error) {
	return s.Submit(ctx, capabilityport.SubmitParams{
		ID:    one,
		Facts: facts(),
		Saved: true,
	})
}

func held(t *testing.T) (*Capability, *effects) {
	t.Helper()
	s, e := started(t)
	prepared(t, s, attach(one))
	e.done = nil
	return s, e
}

func TestOneSendIsGranted(t *testing.T) {
	s, e := held(t)
	got, err := submit(s)
	if err != nil || !got.Granted || got.Dropped != nil {
		t.Fatal(got, err)
	}
	// The page gets what was judged: the copies and the message over them.
	if len(got.Files) != 1 || got.Files[0].Path != "/staging/"+one+"/a.txt" || got.Message != task.Compose(got.Files) {
		t.Fatal(got)
	}
	did(t, e, "verify", "intent")
	// A repeat finds the intent asked for: nothing is read or written.
	if got, err := submit(s); err != errUnconfirmed || got != nil {
		t.Fatal(got, err)
	}
	did(t, e)
}

// A task that expired, or whose facts, copies or conversation changed, gets no
// intent and is given up, its copies and its record.
func TestATaskIsJudgedAgainAtItsSubmit(t *testing.T) {
	for code, change := range map[string]func(*effects, *asked){
		"CHATGPT_ATTACHMENT_PREVIEW_EXPIRED":   func(e *effects, _ *asked) { e.now = e.now.Add(task.Lifetime) },
		"CHATGPT_CONNECTION_NOT_VERIFIED":      func(_ *effects, c *asked) { c.Facts.Settings.Account = "other" },
		"CHATGPT_ATTACHMENT_REFERENCE_MISSING": func(e *effects, _ *asked) { e.fail["verify"] = domain.ErrAttachmentMissing },
	} {
		s, e := held(t)
		cmd := asked{
			ID:    one,
			Facts: facts(),
			Saved: true,
		}
		change(e, &cmd)
		got, err := s.Submit(ctx, capabilityport.SubmitParams{
			ID:    cmd.ID,
			Facts: cmd.Facts,
			Saved: cmd.Saved,
		})
		if err != nil || got.Granted || got.Verdict.Code != code || !got.Verdict.Drop {
			t.Fatal(code, got, err)
		}
		if got.Dropped == nil || !got.Dropped.Removed || got.Dropped.Discard != nil || got.Files != nil || got.Message != "" {
			t.Fatal(code, got)
		}
		if code == "CHATGPT_ATTACHMENT_REFERENCE_MISSING" {
			did(t, e, "verify", "remove", "discard")
		} else {
			did(t, e, "remove", "discard")
		}
	}
}

func TestAPreviewOfAnotherConversationIsGivenUp(t *testing.T) {
	s, e := held(t)
	e.fail["remove"], e.fail["discard"] = unknownStep, refusedStep
	got, err := s.Submit(ctx, capabilityport.SubmitParams{
		ID:    one,
		Facts: facts(),
		Saved: false,
	})
	if err != nil || got.Granted || got.Verdict.Code != "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED" {
		t.Fatal(got, err)
	}
	// What stayed is said beside the reason.
	if got.Dropped == nil || got.Dropped.Removed || got.Dropped.Discard != refusedStep {
		t.Fatal(got.Dropped)
	}
	did(t, e, "verify", "remove", "discard")
}

func TestAPreviewThatOnlyWaitsKeepsItsCopies(t *testing.T) {
	s, e := held(t)
	waiting := facts()
	waiting.Settings.ReviewRequired = true
	got, err := s.Submit(ctx, capabilityport.SubmitParams{
		ID:    one,
		Facts: waiting,
		Saved: true,
	})
	if err != nil || got.Granted || got.Verdict.Code != "CHATGPT_TASK_REQUIRES_REVIEW" || got.Dropped != nil {
		t.Fatal(got, err)
	}
	did(t, e)
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
}

func TestATaskWithoutAnIdentifierIsNotSubmitted(t *testing.T) {
	s, e := held(t)
	if got, err := s.Submit(ctx, capabilityport.SubmitParams{
		ID:    "../" + one,
		Facts: facts(),
		Saved: true,
	}); err != ErrUnavailable || got != nil {
		t.Fatal(got, err)
	}
	did(t, e)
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
		if got, err := submit(s); err != errUnconfirmed || got != nil {
			t.Fatal(name, got, err)
		}
		did(t, e, "verify", "intent", "remove")
		if got, err := submit(s); err != nil || got.Granted || got.Verdict.Code != "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND" {
			t.Fatal(name, got, err)
		}
		// Only what may be left of it is removed again.
		did(t, e, "remove")
	}
}

func TestAReadOnlyTaskHasNoSubmit(t *testing.T) {
	s, e := started(t)
	prepared(t, s, readonly(one))
	if got, err := submit(s); err != nil || got.Granted {
		t.Fatal(got, err)
	}
	did(t, e)
	if s.held == nil {
		t.Fatal("the read-only preview was given up")
	}
}
