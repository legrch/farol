package registry

import (
	"testing"
)

func TestReadAnswersTheCommittedState(t *testing.T) {
	h := opened(t)
	first, second := h.admit(), h.admit()
	state := h.read()
	if state.Revision != "2" || len(state.Tasks) != 2 || state.Tasks[0].TaskId != first || state.Tasks[1].TaskId != second || state.Tasks[0].Label != "ChatGPT task 1" {
		t.Fatalf("%+v", state)
	}
}
