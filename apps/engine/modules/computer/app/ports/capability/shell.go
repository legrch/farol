package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellSelection is a trusted, already qualified shell producer. It consumes
// the SAME admitted execution lease, may inspect native inputs, and returns a
// prepared launch with its fixed physical workspace observer. It must not
// reserve, spawn or signal.
type ShellSelection func(context.Context, Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error)
