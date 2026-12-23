package task

import (
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestACancelRemovesAndDiscards(t *testing.T) {
	for keep, phase := range map[string]string{"false": "delivery_acknowledged", "true": "prepared"} {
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
