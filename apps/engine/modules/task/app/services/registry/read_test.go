package registry

import "testing"

func TestReadAnswersTheWholeState(t *testing.T) {
	w := opened(t)
	first, second := w.admit(), w.admit()
	state := w.read()
	if state.Revision != 2 || len(state.Tasks) != 2 || state.Tasks[0].ID != first || state.Tasks[1].ID != second {
		t.Fatalf("%+v", state)
	}
	// An answer is a copy: changing it changes nothing.
	state.Tasks[0].Label = "changed"
	if got := w.task(first).Label; got != "ChatGPT task 1" {
		t.Fatal(got)
	}
}
