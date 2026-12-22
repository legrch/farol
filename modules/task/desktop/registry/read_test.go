package registry

import (
	"testing"
)

func TestReadAnswersTheCommittedState(t *testing.T) {
	h := opened(t)
	h.change("task.registry.admit", `{"origin":"owner"}`)
	h.change("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`)
	state := h.read()
	if state.Revision != "2" || len(state.Tasks) != 2 || state.Tasks[1].TaskId != "t" || state.Tasks[0].Label != "ChatGPT task 1" {
		t.Fatalf("%+v", state)
	}
}
