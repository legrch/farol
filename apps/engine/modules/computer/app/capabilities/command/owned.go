package command

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Owned lists both clients' commands in one reading of the ledger.
func (r *Capability) Owned() ([]process.OwnedCommand, error) {
	c, err := r.read()
	if err != nil {
		return nil, uncertain()
	}
	if c.d.Ledger == nil {
		return nil, nil
	}
	id := c.d.Identity.Identity()
	var commands []process.OwnedCommand
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		for operation, p := range held.Attempts() {
			if p == nil {
				continue
			}
			client := p.Client()
			if !p.belongs(client, id, held.Entry(operation)) || p.cleaned() {
				continue
			}
			blocked := ownerBlocked(*held.State(), client)
			state := p.ownedState()
			commands = append(commands, process.OwnedCommand{
				Client:      client,
				OperationID: operation,
				Text:        p.shown,
				Folder:      p.folder,
				StartedAt:   p.startedAt,
				State:       state,
				CanStop:     state == process.OwnedRunning && p.service != nil && !p.capturing && !p.execution.Attempted && !blocked,
			})
		}
	})
	return commands, nil
}

// Withdrawal closes admission. The owner can still join the same stop as the drain.
func ownerBlocked(state ledger.State, client identity.Client) bool {
	if client == identity.ClaudeLocal {
		state.DrainingClaudeLocal = false
	}
	return ledger.StartBlocked(state, client)
}

func (p *Attempt) belongs(client identity.Client, id clientport.ConnectorIdentity, entry ledger.Entry) bool {
	if p == nil || !client.Valid() || p.Client() != client || (client == identity.ChatGPT && !p.full) || p.earlier || p.unstarted || entry.Missing || entry.Phase == ledger.Pending || !p.hasService() {
		return false
	}
	origin := p.execution.Origin
	return origin.Host.Client == client && origin.OwnerID == id.OwnerID && origin.ComputerID == id.ComputerID && origin.Host.ProfileID == id.ProfileID
}

func (p *Attempt) cleaned() bool {
	return p.execution.Result != nil && p.execution.Publication != "" && p.collectionErr == nil && p.execution.Result.Observation.GroupCleanup == process.CleanupConfirmed
}

func (p *Attempt) ownedState() process.OwnedState {
	switch {
	case p.cancelling:
		return process.OwnedStopping
	case p.cancelUnknown || p.collectionErr != nil:
		return process.OwnedUnknown
	case p.execution.Result != nil && p.execution.Publication != "":
		return process.OwnedExited
	case p.stopRequested:
		return process.OwnedRequested
	default:
		return process.OwnedRunning
	}
}
