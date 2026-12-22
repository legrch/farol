package publication

import (
	wire "github.com/legrch/farol/gen/desktop/v1"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Reference names the exact pair a current publication carries. A publication
// without one has no exact read; this proves no native or provider membership.
func Reference(read *wire.TaskCodexReadSelection) (controlct.Reference, error) {
	if read == nil {
		return controlct.Reference{}, task.ErrUnavailable
	}
	return controlct.Reference{ThreadID: read.ThreadId, TurnID: read.TurnId}, nil
}

// Copy takes the exact pair out of the publication that retains it, so no caller
// keeps the publication's own pointer once its locks release. An absent pair
// stays absent.
func Copy(read *wire.TaskCodexReadSelection) *wire.TaskCodexReadSelection {
	if read == nil {
		return nil
	}
	out := *read
	return &out
}
