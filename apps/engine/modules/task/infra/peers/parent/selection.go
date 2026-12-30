package parent

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

// Selected is one profile turn projected for Chat over its original journal.
// Its parent comes from that turn, never from the provider's new thread.
type Selected struct {
	Route   *taskrepo.Route
	Binding task.Binding
	Codex   clientport.Provider
	Parent  controlct.Parent
}

func ForTurn(turn capability.ProfileTurn, route repo.SelectedJournal, client clientport.ProfileClient) Selected {
	return Selected{Route: taskrepo.ProfileRoute(route), Binding: turn.Selection.Binding(), Codex: codexclient.ForChat(codexclient.ProfileClient(client)), Parent: controlct.Parent(turn.Parent)}
}
