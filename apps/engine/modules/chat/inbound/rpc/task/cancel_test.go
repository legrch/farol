package task

import (
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestACancelRemovesAndDiscards(t *testing.T) {
	for keep, phase := range map[string]string{
		"false": "delivery_acknowledged",
		"true":  "prepared",
	} {
		h := started(t, private(t))
		answer := h.prepared(one)
		var cancelled wire.ChatTaskCancelled
		h.ok("chat.task.cancel", `{"operationId":"`+one+`","keepRecord":`+keep+`}`, "ChatTaskCancelled", &cancelled)
		if _, err := os.Lstat(answer.Files[0].StagedPath); !cancelled.Removed || !os.IsNotExist(err) {
			t.Fatal(keep, cancelled, err)
		}
		if held := h.record(); string(held.Phase) != phase {
			t.Fatal(keep, held)
		}
	}
}

// A record that was not discarded does not take back that the copies are gone.
func TestACancelAnswersTheRemovalBesideTheRecordThatStayed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	h := started(t, private(t))
	answer := h.prepared(one)
	journal := filepath.Join(h.state, "chatgpt-task-journal")
	if err := os.Chmod(journal, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(journal, 0o700) })
	var cancelled wire.ChatTaskCancelled
	h.ok("chat.task.cancel", `{"operationId":"`+one+`","keepRecord":false}`, "ChatTaskCancelled", &cancelled)
	if _, err := os.Lstat(answer.Files[0].StagedPath); !cancelled.Removed || !os.IsNotExist(err) {
		t.Fatal(cancelled, err)
	}
	if cancelled.Discard == nil || cancelled.Code == nil || *cancelled.Code != "CHATGPT_TASK_JOURNAL_FAILED" {
		t.Fatal(cancelled.Discard, cancelled.Code)
	}
}
