// Package custody owns the connector's control plane key and its change behind
// a fence in the settings document. Every answer is done, refused (provably
// nothing was written) or unknown, and unknown is never retried by itself.
//
// A key change first asks the authority's owner for its reservation, which is
// only tried and never waited for, and keeps it through the change. One gate
// admits one change of this capability at a time. The order of the locks is: that
// reservation, this gate, then the settings owner's turn (inside one change of
// the record), then mu, then the settings owner's own snapshot lock. The settings
// owner does not call into this capability, under its turn or anywhere else;
// whoever wires them must keep it so. Recovery takes mu alone, so it answers
// while a change is under way.
package custody

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeInput       = "SETTINGS_INPUT_INVALID"
	codeUnavailable = "SETTINGS_UNAVAILABLE"
	codeWrite       = "SETTINGS_WRITE_FAILED"
	codeRuntime     = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	codeStale       = "CONNECTOR_RECOVERY_STALE"
	codeRunning     = "CONNECTOR_STOP_REQUIRED"
	codeBusy        = "CONNECTOR_ALREADY_RUNNING"
	codeTask        = "CHATGPT_TASK_IN_PROGRESS"
	codeRequired    = "CONNECTOR_CREDENTIAL_REQUIRED"
	codeStore       = "CONNECTOR_CREDENTIAL_STORE_FAILED"
	codeCredential  = "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"
)

// Deps are the owners around the key.
type Deps struct {
	Authority capabilityport.KeyReservation
	Records   capabilityport.SettingsRecord
	Display   capabilityport.RecoveryDisplay
	Keys      repoport.CredentialFile
	Process   capabilityport.ConnectorProcess
	// Tunnel proves that no client of an earlier core runs. It may wait a bounded
	// time for such a client's end.
	Tunnel capabilityport.ClientExit
}

// Capability is the one owner of the connector key.
type Capability struct {
	deps Deps
	// turn admits one command at a time.
	turn gate.Lock
	// mu guards retained, which is read beside a command.
	mu       gate.Lock
	retained *retained
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Capability {
	return &Capability{
		deps: deps,
		turn: gate.New(),
		mu:   gate.New(),
	}
}

func (c *Capability) answer(ctx context.Context, status connector.RecordStatus, code string) capabilityport.KeyAnswer {
	return capabilityport.KeyAnswer{
		Status:   status,
		Code:     code,
		Document: c.deps.Records.Current(ctx),
	}
}

func (c *Capability) done(ctx context.Context) capabilityport.KeyAnswer {
	return c.answer(ctx, connector.RecordDone, "")
}

func (c *Capability) refused(ctx context.Context, code string) capabilityport.KeyAnswer {
	return c.answer(ctx, connector.RecordRefused, code)
}

func (c *Capability) unknown(ctx context.Context, code string) capabilityport.KeyAnswer {
	return c.answer(ctx, connector.RecordUnknown, code)
}

// passed is the record's own answer as this command's.
func (c *Capability) passed(ctx context.Context, recorded connector.Recorded) capabilityport.KeyAnswer {
	return c.answer(ctx, recorded.Status, recorded.Code)
}

// unrecorded answers a settlement that failed after the key or its fence was
// written: unknown, over the latest settings, whatever refused it. A code of
// its own stays only where it already reads as unknown.
func (c *Capability) unrecorded(ctx context.Context, recorded connector.Recorded) capabilityport.KeyAnswer {
	if recorded.Status == connector.RecordDone {
		return capabilityport.KeyAnswer{
			Status:   connector.RecordDone,
			Document: recorded.Document,
		}
	}
	switch recorded.Code {
	case codeWrite, codeRuntime, codeCredential:
		return c.unknown(ctx, recorded.Code)
	}
	return c.unknown(ctx, codeCredential)
}

// answered is the answer to one change, with what can still be settled after it.
func (c *Capability) answered(ctx context.Context, answer capabilityport.KeyAnswer) capabilityport.KeyAnswer {
	answer.Recovery = c.owned(ctx).recovery()
	return answer
}

// The owner settles the fence it set whenever it KNOWS the outcome. A
// settlement that itself failed is kept here, in this process only, and retried
// by the next key change; a restart forgets it. It is bound to the exact fenced
// document (generation and the revision the begin step published): any other
// write moves the revision, after which the owner can no longer prove it owns
// the fence. A key file outcome that reading the file back did not settle
// retains nothing and stays fenced. A new key that names the
// fence takes it over, whether anybody retains it or not: see adopt.
type retained struct {
	generation uint64
	revision   uint64
	// complete settles a stored key; otherwise the fence is only released.
	complete bool
	digest   string
	tunnelID string
}

func (r *retained) recovery() *connector.KeyRecovery {
	if r == nil {
		return nil
	}
	out := &connector.KeyRecovery{
		Generation: r.generation,
		Revision:   r.revision,
	}
	if r.complete {
		tunnel := r.tunnelID
		out.TunnelID = &tunnel
	}
	return out
}

// owned is the retained settlement while the document still is the one it was
// made over; one that is not is dropped here. A completion also needs a known
// runtime.
func (c *Capability) owned(ctx context.Context) *retained {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := c.retained
	if held == nil {
		return nil
	}
	if current := c.deps.Records.Current(ctx); current != nil {
		record, err := settings.Held(current)
		if err == nil && record.Connect.OutcomeUnknown && record.Connector.Generation == held.generation &&
			record.Revision == held.revision && (!held.complete || !record.RuntimeUnknown()) {
			return held
		}
	}
	c.publishRetained(nil)
	return nil
}

func (c *Capability) retain(next *retained) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishRetained(next)
}

// Keep the notification under mu so an earlier identity cannot arrive last.
// The display takes only the settings snapshot lock.
func (c *Capability) publishRetained(next *retained) {
	c.retained = next
	if c.deps.Display != nil {
		c.deps.Display.ShowRecovery(next.recovery())
	}
}
