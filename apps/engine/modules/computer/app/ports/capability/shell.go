package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellSelector is a trusted, already qualified shell producer. It consumes
// the SAME admitted execution lease, may inspect native inputs, and returns a
// prepared launch with its fixed physical workspace observer. It must not
// reserve, spawn or signal.
type ShellSelector interface {
	Select(context.Context, SelectShellParams) (*SelectShellResult, error)
}

type SelectShellParams struct {
	Execution Execution
	Input     process.ShellInput
}

type SelectShellResult struct {
	Prepared  clientport.Prepared
	Workspace clientport.ObservationWorkspace
}
