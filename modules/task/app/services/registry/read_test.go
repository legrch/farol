package registry

import "testing"

func TestReadAnswersTheWholeState(t *testing.T) {
	w := opened(t)
	w.thread("a")
	w.thread("b")
	state := w.read()
	if state.Revision != 2 || len(state.Tasks) != 2 || state.Tasks[0].ID != "a" || state.Tasks[1].ID != "b" {
		t.Fatalf("%+v", state)
	}
	// An answer is a copy: changing it changes nothing.
	state.Tasks[0].Label = "changed"
	if w.task("a").Label != "Codex task 1" {
		t.Fatal(w.task("a").Label)
	}
}
