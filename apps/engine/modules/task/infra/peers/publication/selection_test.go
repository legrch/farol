package publication

import (
	"testing"

	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func TestSelectedReadsOnlyItsOwnSelection(t *testing.T) {
	known := &codexclient.AuthoritySnapshot{}
	held := &Selection{Codex: known}
	if got := Selected(held); got.Codex != known {
		t.Fatal("selection", got)
	}
	var none *Selection
	for name, carried := range map[string]any{
		"no publication": nil,
		"nil selection":  none,
		"another value":  known,
		"value":          *held,
	} {
		if got := Selected(carried); got != (Selection{}) {
			t.Fatal(name, got)
		}
	}
}
