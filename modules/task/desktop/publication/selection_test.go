package publication

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestCarriedReadsOnlyItsOwnSelection(t *testing.T) {
	codex, read := "codex", &wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}
	held := &Selection[string]{Codex: &codex, Read: read}
	if got := Carried[string](held); got.Codex != &codex || got.Read != read {
		t.Fatal("selection", got)
	}
	var none *Selection[string]
	for name, carried := range map[string]any{"no record": nil, "nil selection": none, "another value": &codex, "another snapshot": &Selection[int]{Read: read}, "value": *held} {
		if got := Carried[string](carried); got != (Selection[string]{}) {
			t.Fatal(name, got)
		}
	}
}
