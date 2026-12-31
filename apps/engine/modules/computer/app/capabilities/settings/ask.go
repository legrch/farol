package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Ask makes one change that the desktop asks for by itself. A kind that is another owner's, or an input that is no change, is refused before
// anything is asked.
func (s *Capability) Ask(ctx context.Context, asked request.Asked) Outcome {
	change, err := asked.Command(s.deps.BuildID)
	if err != nil || !change.Recordable() {
		return s.refused(codeInvalid)
	}
	return s.Change(ctx, change)
}
