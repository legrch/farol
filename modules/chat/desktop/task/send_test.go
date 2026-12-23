package task

import (
	"os"
	"testing"

	service "github.com/legrch/farol/modules/chat/domain/task"
)

func TestOneSubmitIsGranted(t *testing.T) {
	h := started(t, private(t))
	h.prepared(one)
	if got := h.submitted(one); !got.Granted {
		t.Fatal(got)
	}
	if held := h.record(); held.Phase != "dispatch_intent" {
		t.Fatal(held)
	}
	h.failed("chat.task.submit", key(one), "unknown", "CHATGPT_TASK_JOURNAL_FAILED")
}

func TestACopyChangedOnDiskIsNotUploaded(t *testing.T) {
	h := started(t, private(t))
	answer := h.prepared(one)
	if err := os.WriteFile(answer.Files[0].StagedPath, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := h.submitted(one)
	if got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_REFERENCE_MISSING" || !got.Drop {
		t.Fatal(got)
	}
	if held := h.record(); held.Phase != "prepared" {
		t.Fatal(held)
	}
}

func TestAnExpiredPreviewGetsNoIntent(t *testing.T) {
	h := started(t, private(t))
	h.prepared(one)
	h.clock.by = service.Lifetime
	got := h.submitted(one)
	if got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED" || h.record().Phase != "prepared" {
		t.Fatal(got)
	}
}

// The core is lost after it granted: the next one knows no task, and the
// ledger's recovery made the intent an unknown result that is never sent again.
func TestAfterALostCoreTheGrantedTaskIsNeverSentAgain(t *testing.T) {
	state := private(t)
	first := started(t, state)
	first.prepared(one)
	if got := first.submitted(one); !got.Granted {
		t.Fatal(got)
	}
	next := started(t, state)
	if got := next.submitted(one); got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND" {
		t.Fatal(got)
	}
	held := next.record()
	if held.Phase != "result_retained" || held.Result.State != "outcome_unknown" {
		t.Fatal(held)
	}
	// Nor can a new preview take its place before the owner took the result.
	next.failed("chat.task.prepare", preparation(other, picked(t, "x")), "refused", "CHATGPT_TASK_JOURNAL_ACTIVE")
}
