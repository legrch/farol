package task

import (
	"os"
	"slices"
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOneSubmitIsGranted(t *testing.T) {
	h := started(t, private(t))
	copies := h.prepared(one).Files
	got := h.submitted(one)
	if !got.Granted || got.Dropped != nil || got.Send == nil || !slices.Equal(got.Send.Files, copies) {
		t.Fatal(got)
	}
	if !strings.Contains(got.Send.Prompt, "- note.txt · text/plain · 7 bytes") {
		t.Fatal(got.Send.Prompt)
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
	if got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_REFERENCE_MISSING" || got.Send != nil || got.Dropped == nil || !got.Dropped.Removed {
		t.Fatal(got)
	}
	if held := h.record(); held.Phase != "delivery_acknowledged" || held.HasResult {
		t.Fatal(held)
	}
}

func TestAnExpiredPreviewGetsNoIntent(t *testing.T) {
	h := started(t, private(t))
	h.prepared(one)
	h.clock.by = service.Lifetime
	got := h.submitted(one)
	if got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED" || h.record().Phase != "delivery_acknowledged" {
		t.Fatal(got)
	}
}

// The core is lost after it granted and the next one is fresh, as in the
// product: it knows no task, leaves the intent as it was, takes no preview in
// its place and removes the copies.
func TestAfterALostCoreAFreshStartKeepsTheIntentAndNeverSendsAgain(t *testing.T) {
	state := private(t)
	first := started(t, state)
	answer := first.prepared(one)
	if got := first.submitted(one); !got.Granted {
		t.Fatal(got)
	}
	intent := first.record()
	next := starting(t, state, true)
	next.ok("chat.task.recover", `{}`, "ChatTaskRecovered", &wire.ChatTaskRecovered{})
	if _, err := os.Lstat(answer.Files[0].StagedPath); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got := next.submitted(one); got.Granted || got.Code == nil || *got.Code != "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND" {
		t.Fatal(got)
	}
	next.failed("chat.task.prepare", preparation(other, picked(t, "x")), "refused", "CHATGPT_TASK_JOURNAL_FAILED")
	if held := next.record(); held.ID != one || held.Phase != "dispatch_intent" || held.HasResult || !held.Updated.Equal(intent.Updated) {
		t.Fatal(held)
	}
}

// The same loss before a start that is not fresh: the ledger's recovery makes
// the intent an unknown result, which is never sent again either.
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
