package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// ChatGPT keeps the list it was given, so no setting and no engine shapes it.
func TestListIsTheSameOnEveryConnection(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	want := string(document.Compact(read(t, golden+"tools-list/all.json")))
	bare := openCommands(t, nil, nil, nil, authority.NoCommands)
	full := openCommands(t, append(r.capabilities, "computer.process.list", "computer.process.input"), nil, nil, authority.FullCommands)
	for name, s := range map[string]session{
		"nothing served":    bare,
		"everything served": full,
	} {
		if got := string(s.List()); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
