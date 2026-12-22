package publication

import (
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

func TestSelectedReadsOnlyItsOwnSelection(t *testing.T) {
	codex, read := &codexclient.AuthoritySnapshot{}, &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}
	held := &Selection{Codex: codex, Read: read}
	if got := Selected(held); got.Codex != codex || got.Read != read {
		t.Fatal("selection", got)
	}
	var none *Selection
	for name, carried := range map[string]any{"no publication": nil, "nil selection": none, "another value": codex, "value": *held} {
		if got := Selected(carried); got != (Selection{}) {
			t.Fatal(name, got)
		}
	}
}

func TestNamedNeedsAnExactRead(t *testing.T) {
	codex := &codexclient.AuthoritySnapshot{}
	got, ref, err := Named(&Selection{Codex: codex, Read: &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}})
	if err != nil || got != codex || ref != (controlct.Reference{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(got, ref, err)
	}
	for name, carried := range map[string]any{"no publication": nil, "without a read": &Selection{Codex: codex}} {
		if _, ref, err := Named(carried); err != task.ErrUnavailable || ref != (controlct.Reference{}) {
			t.Fatal(name, ref, err)
		}
	}
}
