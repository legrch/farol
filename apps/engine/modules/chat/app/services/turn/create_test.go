package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestACreationReachesTheOwnerWhole(t *testing.T) {
	previous := "previous"
	cmd := CreateCommand{OperationID: "operation", SessionID: "session", Previous: &previous, Prompt: "prompt", Required: selection.RequiredControls{Mode: true}, Selection: selection.Selection{ModelID: "model"}, Resolution: selection.ModelResolution{TranslationID: "translation"}}
	asked := capability.NewTurn{OperationID: "operation", SessionID: "session", Previous: &previous, Prompt: "prompt", Required: cmd.Required, Selection: cmd.Selection, Resolution: cmd.Resolution}
	passes(t, func(s *Service, ctx context.Context) (*CreateResult, error) { return s.Create(ctx, cmd) },
		[]any{"create", asked}, &CreateResult{Handle: "handle", Binding: binding})
}
