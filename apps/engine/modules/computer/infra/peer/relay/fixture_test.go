package relay

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestCallOfSelectsThePublishedCall(t *testing.T) {
	actual := new(conversation.ComputerCall)
	if CallOf(&call{actual: actual}) != actual || CallOf(nil) != nil || CallOf(&call{actual: &returns{}}) != nil {
		t.Fatal("call seam")
	}
}
