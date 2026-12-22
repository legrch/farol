package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// CurrentCodexTaskSource is trusted Root composition, not a renderer or wire
// grant. Its current reader must read the actual settings owner on every call;
// native startup still needs the qualified host witness and exclusive journal.
type CurrentCodexTaskSource struct {
	Authority  codexclient.SelectionAuthorityOptions
	Delivery   port.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

// BeginCurrentCodex begins over Task's immutable selection authority.
func (s *TaskSelector) BeginCurrentCodex(ctx context.Context, input CurrentCodexTaskSource) (*wire.TaskHandle, error) {
	selector, err := s.constructed()
	if err != nil {
		return nil, err
	}
	begun, err := selector.Current(ctx, profile.CurrentCommand{Authority: codexclient.ProfileAuthority(input.Authority),
		Selection: codexclient.ProfileSelection{Selection: input.Authority.Selected.Selection, Followup: input.Authority.Selected.Followup},
		Delivery:  input.Delivery, ChatHandle: input.ChatHandle, Parent: task.Parent(input.Parent)})
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: begun.HandleID}, nil
}
