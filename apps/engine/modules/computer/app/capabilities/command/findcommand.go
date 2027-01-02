package command

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// FindCommand looks once at the ledger for the operation reader asks about. A record
// this root does not own is Missing, a released one is Stored, and any other
// found command is the live one.
func (r *Capability) FindCommand(params capabilityport.FindCommandParams) (*capabilityport.FindCommandResult, error) {
	operation := params.Operation

	c, _ := r.read()
	if !c.ready() {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	var err error
	var retained *Attempt
	var service capabilityport.Process
	var workspace clientport.ObservationWorkspace
	var kept *released
	var facts process.Completion
	stored := false
	scope := params.Reader.ConnectorScope()
	if !scope.Host.Client.Valid() {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		attempt, exists := original(held, operation)
		entry := held.Entry(operation)
		switch {
		case !exists:
			stored = true
		case foreign(entry, attempt, scope.Host.Client):
			err = refuse("PROCESS_RESULT_UNAVAILABLE")
		case attempt == nil:
			err = refuse("PROCESS_HANDLE_MISMATCH")
		case attempt.execution.Origin != (process.ConnectorScope{}) && !attempt.execution.Origin.BelongsTo(scope.ConnectionID):
			err = refuse("PROCESS_RESULT_UNAVAILABLE")
		case entry.Phase == ledger.Pending || attempt.cancelUnknown || attempt.collectionErr != nil:
			err = uncertain()
		case attempt.execution.Origin == (process.ConnectorScope{}):
			err = refuse("PROCESS_UNAVAILABLE")
		default:
			retained, service, workspace = attempt, attempt.service, attempt.workspace
			if kept = attempt.released; kept != nil {
				facts = *attempt.execution.Result
			}
		}
	})
	if stored {
		return &capabilityport.FindCommandResult{
			Reader:  c.guard(params.Reader, operation, nil),
			Journal: c.d.Journal,
			Missing: true,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	found := &capabilityport.FindCommandResult{
		Reader:    c.guard(params.Reader, operation, retained),
		Journal:   c.d.Journal,
		Process:   service,
		Workspace: workspace,
	}
	if kept != nil {
		found.Stored = &capabilityport.StoredProcess{
			Facts:       facts,
			State:       kept.state,
			Publication: kept.publication,
			Stdout:      kept.stdout,
			Stderr:      kept.stderr,
		}
		return found, nil
	}
	if service == nil || workspace == nil && !retained.full {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	return found, nil
}

// foreign also covers pending admissions and a different operation kind at the
// same ID. An earlier journal record has to answer for its own client.
func foreign(entry ledger.Entry, attempt *Attempt, caller identity.Client) bool {
	if attempt != nil {
		return attempt.Client() != caller
	}
	return entry.Client.Valid() && entry.Client != caller
}
