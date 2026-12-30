package parent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

type chosen struct{ clientport.ProfileSelection }

func (chosen) Binding() task.Binding { return task.Binding{HostID: "selected"} }

func TestForTurnPreservesTheSelectedParentAndMissingClient(t *testing.T) {
	got := ForTurn(capability.ProfileTurn{Selection: chosen{}, Parent: task.Parent{ThreadID: "parent", TurnID: "original"}}, nil, nil)
	if got.Codex != (*codexclient.Client)(nil) || got.Route != nil || got.Binding.HostID != "selected" || got.Parent != (controlct.Parent{ThreadID: "parent", TurnID: "original"}) {
		t.Fatal(got)
	}
}
