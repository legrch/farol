package task

import (
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A restart forgets the task: what it left is removed and nothing was sent.
func TestTheNextStartRemovesWhatWasLeft(t *testing.T) {
	state := private(t)
	answer := started(t, state).prepared(one)
	next := started(t, state)
	next.ok("chat.task.recover", `{}`, "ChatTaskRecovered", &wire.ChatTaskRecovered{})
	if _, err := os.Lstat(answer.Files[0].StagedPath); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if held := next.record(); held.Phase != "delivery_acknowledged" {
		t.Fatal(held)
	}
}
