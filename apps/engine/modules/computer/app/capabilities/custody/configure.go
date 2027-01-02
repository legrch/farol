package custody

import (
	"cmp"
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var _ capabilityport.ConnectionKeys = (*Capability)(nil)

// Configure makes the key change of saving and connecting, whose caller holds
// the reservation and the slot: the change asks for neither. Once the fence is
// begun it runs to its end whatever becomes of the caller.
func (c *Capability) Configure(ctx context.Context, change capabilityport.KeyChange) capabilityport.KeyAnswer {
	ctx = context.WithoutCancel(ctx)
	// Input is refused before anything is asked, as the desktop parses it first.
	if !connector.ValidTunnelID(change.TunnelID) || change.Key != nil && !change.Key.Valid() {
		return c.answered(ctx, c.refused(ctx, codeInput))
	}
	c.turn.Lock()
	defer c.turn.Unlock()
	return c.answered(ctx, c.configure(ctx, &change.Binding, true, change.Recovery, change.TunnelID, change.Key))
}

// configure is the change both callers make, under the reservation and the gate.
// binding is nil where the caller bound none, and named says that the request
// says which recovery it settles, or that it settles none.
func (c *Capability) configure(ctx context.Context, binding *connector.KeyBinding, named bool, recovery *connector.KeyRecovery, tunnelID string, key *connector.Secret) capabilityport.KeyAnswer {
	held, left := c.owned(ctx), (*retained)(nil)
	// Only a key that names the fence may take over one nobody retained.
	if held == nil && key != nil && named && recovery != nil {
		left = c.standing(ctx)
	}
	if named {
		// The identity is checked at the effect itself: a request that names
		// none never settles a retained fence, and one that names a fence is
		// admitted only over that exact one.
		switch {
		case recovery == nil && held != nil:
			return c.refused(ctx, codeRuntime)
		case recovery != nil && !recovery.Same(cmp.Or(held, left).recovery()):
			return c.refused(ctx, codeStale)
		}
	}
	if current := c.deps.Records.Current(ctx); current != nil {
		record, err := settings.Held(current)
		if err != nil {
			return c.refused(ctx, codeUnavailable)
		}
		if binding != nil && (record.Revision != binding.Revision || current.Text("computer.computerId") != binding.ComputerID) {
			return c.refused(ctx, "CONNECTOR_SETUP_BINDING_CHANGED")
		}
		if record.RuntimeUnknown() || record.Connect.OutcomeUnknown && held == nil && left == nil {
			return c.refused(ctx, codeRuntime)
		}
	}
	switch state := c.deps.Process.State(); {
	case state.Unresolved:
		return c.refused(ctx, codeRuntime)
	case state.Running:
		return c.refused(ctx, codeRunning)
	case key != nil && !c.absent(ctx, state):
		// A client an earlier core left would go on with the old key.
		return c.refused(ctx, codeBusy)
	}
	if left != nil {
		return c.adopt(ctx, *left, tunnelID, *key)
	}
	if held != nil && held.complete {
		return c.complete(ctx, *held, named, tunnelID, key)
	}
	if held != nil {
		released := c.release(ctx, held.generation, held.revision)
		if released.Status != connector.RecordDone {
			return c.unrecorded(ctx, released)
		}
		if binding != nil {
			if released.Document == nil {
				return c.unknown(ctx, codeCredential)
			}
			binding = &connector.KeyBinding{
				ComputerID: binding.ComputerID,
				Revision:   released.Document.Count("revision"),
			}
		}
	}
	if key == nil {
		return c.retunnel(ctx, tunnelID)
	}
	return c.replace(ctx, tunnelID, *key, binding)
}

// absent proves that no client runs, not even one an earlier core left.
func (c *Capability) absent(ctx context.Context, state connector.Process) bool {
	return !state.Running && !state.Unresolved && c.deps.Tunnel != nil && c.deps.Tunnel.Left(ctx) == nil
}

// retunnel saves the tunnel beside the key that is already there.
func (c *Capability) retunnel(ctx context.Context, tunnelID string) capabilityport.KeyAnswer {
	stored, err := c.deps.Keys.HasCredential()
	if err != nil {
		return c.refused(ctx, codeStore)
	}
	if !stored {
		// The request is refused whether or not the absence can be noted.
		c.deps.Records.Record(ctx, request.Credential(connector.CredentialMissing))
		return c.refused(ctx, codeRequired)
	}
	if saved := c.deps.Records.Record(ctx, request.Tunnel(tunnelID)); saved.Status != connector.RecordDone {
		return c.passed(ctx, saved)
	}
	// The tunnel is saved: the step after it cannot read as refused.
	return c.unrecorded(ctx, c.deps.Records.Record(ctx, request.Credential(connector.CredentialStored)))
}

// replace writes a new key behind the fence. The settings own that admission
// fence before the file can be replaced: a failure that the file's own bytes do
// not settle is an uncertain effect, not a known refusal or permission to submit
// the key again.
func (c *Capability) replace(ctx context.Context, tunnelID string, key connector.Secret, binding *connector.KeyBinding) capabilityport.KeyAnswer {
	before := c.deps.Records.Current(ctx)
	begun := c.deps.Records.Record(ctx, request.KeyBegun(binding))
	if begun.Status != connector.RecordDone {
		// A failed readback may still have published the fence. When the document
		// is exactly the begin step's output, the key file never ran.
		if generation, revision, raised := raisedFence(before, begun.Document); raised {
			if released := c.release(ctx, generation, revision); released.Status != connector.RecordDone {
				return c.unrecorded(ctx, released)
			}
		}
		return c.passed(ctx, begun)
	}
	if begun.Document == nil {
		return c.unknown(ctx, codeCredential)
	}
	generation, revision := begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	switch err := c.deps.Keys.SaveCredential(key); {
	case errors.Is(err, repoport.CredentialKept):
		// Only a failure over which the file provably holds the old key leaves
		// that key in place.
		if released := c.release(ctx, generation, revision); released.Status != connector.RecordDone {
			return c.unrecorded(ctx, released)
		}
		return c.refused(ctx, codeStore)
	case err != nil:
		return c.unknown(ctx, codeCredential)
	}
	return c.settle(ctx, retained{
		generation: generation,
		revision:   revision,
		complete:   true,
		digest:     key.Digest(),
		tunnelID:   tunnelID,
	})
}

// settle completes the fence over a stored key, which is retained until then.
func (c *Capability) settle(ctx context.Context, stored retained) capabilityport.KeyAnswer {
	c.retain(&stored)
	completed := c.deps.Records.Record(ctx, request.KeyCompleted(stored.tunnelID, stored.generation, stored.revision))
	if completed.Status == connector.RecordDone || completed.SourceChanged {
		c.retain(nil)
	}
	return c.unrecorded(ctx, completed)
}

// raisedFence reports that after is before with exactly the begin step's fence.
func raisedFence(before, after *document.Object) (uint64, uint64, bool) {
	const flag, generation = "setup.connect.outcomeUnknown", "connectors.secureMcp.generation"
	if before == nil || after == nil || before.Flag(flag) || !after.Flag(flag) ||
		after.Count(generation) != before.Count(generation)+1 ||
		after.Count("revision") != before.Count("revision")+1 {
		return 0, 0, false
	}
	return after.Count(generation), after.Count("revision"), true
}
