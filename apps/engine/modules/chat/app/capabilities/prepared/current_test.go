package prepared

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// judged has both answers of the desktop's one question.
type judged struct {
	Refusal string
	Verdict task.Verdict
}

func ask(t *testing.T, s *Capability, kind operation.Kind, id string, facts task.Facts) judged {
	t.Helper()
	currentResult, err := s.Current(ctx, capabilityport.CurrentParams{
		Kind:      kind,
		Workspace: "w",
		ID:        id,
		Shown:     "",
		Facts:     facts,
	})
	if err != nil {
		t.Fatal(err)
	}
	refusal, verdict := currentResult.Refusal, currentResult.Verdict
	return judged{refusal, verdict}
}

func TestWhetherAPreviewMayBeMade(t *testing.T) {
	s, e := started(t)
	if got := ask(t, s, operation.Readonly, "", facts()); got.Refusal != "" || got.Verdict != (task.Verdict{}) {
		t.Fatal(got)
	}
	changed := facts()
	changed.Settings = nil
	if got := ask(t, s, operation.Attachment, "", changed); got.Refusal != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got)
	}
	prepared(t, s, readonly(one))
	currentResult, err := s.Current(ctx, capabilityport.CurrentParams{
		Kind:      operation.Attachment,
		Workspace: "",
		ID:        "",
		Shown:     one,
		Facts:     facts(),
	})
	if err != nil {
		t.Fatal(err)
	}
	refused := currentResult.Refusal
	if refused != "CHATGPT_ATTACHMENT_PREVIEW_PENDING" {
		t.Fatal(refused, err)
	}
	// An expired preview of the other kind holds nothing back.
	e.now = e.now.Add(task.Lifetime)
	if got := ask(t, s, operation.Attachment, "", facts()); got.Refusal != "" {
		t.Fatal(got)
	}
	did(t, e)
}

func TestTheHeldPreviewIsJudgedAndNothingIsWritten(t *testing.T) {
	s, e := started(t)
	prepared(t, s, attach(one))
	e.done = nil
	if got := ask(t, s, operation.Attachment, one, facts()).Verdict; got != (task.Verdict{
		Stands:      true,
		Confirmable: true,
	}) {
		t.Fatal(got)
	}
	did(t, e, "verify")
	e.fail["verify"] = domain.ErrAttachmentMissing
	if got := ask(t, s, operation.Attachment, one, facts()).Verdict; got.Code != "CHATGPT_ATTACHMENT_REFERENCE_MISSING" || !got.Drop || !got.Stands {
		t.Fatal(got)
	}
	did(t, e, "verify")
	for _, absent := range []string{other, one} {
		kind, want := operation.Attachment, "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND"
		if absent == one {
			kind, want = operation.Readonly, "CHATGPT_TASK_PREVIEW_NOT_FOUND"
		}
		if got := ask(t, s, kind, absent, facts()).Verdict; got.Code != want || !got.Drop {
			t.Fatal(got)
		}
	}
	did(t, e)
}
