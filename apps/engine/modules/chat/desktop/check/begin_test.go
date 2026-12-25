package check

import (
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestACheckIsBegunOnceAndItsRecordIsItsOwn(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	if got := h.begun(); !strings.Contains(got.Prompt, "the selected Farol app") || got.AppName != "Farol" {
		t.Fatal(got)
	}
	h.refused("chat.check.begin", begins, "refused", failed)
	h.refused("chat.check.begin", strings.ReplaceAll(begins, one, other), "refused", failed)
	h.refused("chat.check.begin", strings.ReplaceAll(begins, "connection", "attachment"), "refused", "invalid_ingress_request")

	// A check that a stop left before its intent sent nothing.
	again, waiting := started(t, directory)
	if len(waiting) != 0 {
		t.Fatal(waiting)
	}
	again.refused("chat.check.begin", begins, "refused", "CHATGPT_TASK_JOURNAL_ACTIVE")
	again.refused("chat.check.intent", key, "refused", failed)
}

// The cause reaches the desktop as Computer named it, and nothing is stored.
func TestACauseIsAnsweredBeforeAnythingIsStored(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	before, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	unnamed := strings.ReplaceAll(begins, `,"appName":"Farol"`, "")
	h.over.cause = failure.New(failure.Refused, "CONNECTOR_APP_TARGET_REQUIRED")
	h.refused("chat.check.begin", unnamed, "refused", "CONNECTOR_APP_TARGET_REQUIRED")
	if after, err := os.ReadDir(directory); err != nil || len(after) != len(before) {
		t.Fatal(after, err)
	}
	h.over.cause = nil
	h.refused("chat.check.begin", strings.ReplaceAll(begins, `"Farol"`, `"Another"`), "refused", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
	h.refused("chat.check.begin", strings.ReplaceAll(begins, `"Farol"`, `""`), "refused", "invalid_ingress_request")
	var answer wire.ChatCheckBegun
	h.ok("chat.check.begin", unnamed, "ChatCheckBegun", &answer)
	if answer.AppName != "Farol" || !strings.Contains(answer.Prompt, "the selected Farol app") {
		t.Fatal(answer)
	}
}
