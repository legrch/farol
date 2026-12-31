package custody

import (
	"cmp"
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ConfigureCommand changes the tunnel and, with a Key, the control plane key.
type ConfigureCommand struct {
	TunnelID string
	Key      *connector.Secret
	// Setup is nil for a plain change, which settles whatever is retained.
	Setup *Setup
	// Held says that the caller holds the reservation and the connector's slot
	// already, as saving and connecting does: the change asks for neither.
	Held bool
}

// ConfigureResult is its answer, with what can still be settled after it.
type ConfigureResult struct {
	Outcome
	Recovery *Recovery
}

// Configure makes one key change, a plain one and the one of saving and
// connecting alike. Once the fence is begun it runs to its end whatever becomes
// of the caller.
func (s *Service) Configure(ctx context.Context, command ConfigureCommand) (*ConfigureResult, error) {
	ctx = context.WithoutCancel(ctx)
	answered := func(outcome Outcome) (*ConfigureResult, error) {
		return &ConfigureResult{Outcome: outcome, Recovery: s.owned(ctx).recovery()}, nil
	}
	// Input is refused before anything is asked, as the desktop parses it first.
	if !connector.ValidTunnelID(command.TunnelID) || command.Key != nil && !command.Key.Valid() {
		return answered(s.refused(ctx, codeInput))
	}
	if !command.Held {
		release, refused := s.deps.Authority.ReserveKeyChange(ctx)
		if release == nil {
			return answered(s.passed(ctx, refused))
		}
		defer release()
	}
	s.turn.lock()
	defer s.turn.unlock()
	return answered(s.configure(ctx, command))
}

// Setup is a change made as part of saving and connecting: it names the
// recovery it means to settle, or none.
type Setup struct {
	Binding  *connector.KeyBinding
	Recovery *Recovery
}

func (s *Service) configure(ctx context.Context, command ConfigureCommand) Outcome {
	var binding *connector.KeyBinding
	if command.Setup != nil {
		binding = command.Setup.Binding
	}
	held, left := s.owned(ctx), (*retained)(nil)
	// Only a key that names the fence may take over one nobody retained.
	if setup := command.Setup; held == nil && command.Key != nil && setup != nil && setup.Recovery != nil {
		left = s.standing(ctx)
	}
	if setup := command.Setup; setup != nil {
		// The identity is checked at the effect itself: a request that names
		// none never settles a retained fence, and one that names a fence is
		// admitted only over that exact one.
		switch {
		case setup.Recovery == nil && held != nil:
			return s.refused(ctx, codeRuntime)
		case setup.Recovery != nil && !setup.Recovery.same(cmp.Or(held, left).recovery()):
			return s.refused(ctx, codeStale)
		}
	}
	if current := s.deps.Records.Current(ctx); current != nil {
		record, err := settings.Held(current)
		if err != nil {
			return s.refused(ctx, codeUnavailable)
		}
		if binding != nil && (record.Revision != binding.Revision || current.Text("computer.computerId") != binding.ComputerID) {
			return s.refused(ctx, "CONNECTOR_SETUP_BINDING_CHANGED")
		}
		if runtimeUnknown(record) || record.Connect.OutcomeUnknown && held == nil && left == nil {
			return s.refused(ctx, codeRuntime)
		}
	}
	switch state := s.deps.Process.State(); {
	case state.Unresolved:
		return s.refused(ctx, codeRuntime)
	case state.Running:
		return s.refused(ctx, codeRunning)
	case command.Key != nil && !s.absent(ctx, state):
		// A client an earlier core left would go on with the old key.
		return s.refused(ctx, codeBusy)
	}
	if left != nil {
		return s.adopt(ctx, *left, command.TunnelID, *command.Key)
	}
	if held != nil && held.complete {
		return s.complete(ctx, *held, command)
	}
	if held != nil {
		released := s.release(ctx, held.generation, held.revision)
		if released.Status != Done {
			return s.unrecorded(ctx, released)
		}
		if binding != nil {
			if released.Document == nil {
				return s.unknown(ctx, codeCredential)
			}
			binding = &connector.KeyBinding{ComputerID: binding.ComputerID, Revision: released.Document.Count("revision")}
		}
	}
	if command.Key == nil {
		return s.retunnel(ctx, command.TunnelID)
	}
	return s.replace(ctx, command.TunnelID, *command.Key, binding)
}

// absent proves that no client runs, not even one an earlier core left.
func (s *Service) absent(ctx context.Context, state connector.Process) bool {
	return !state.Running && !state.Unresolved && s.deps.Left != nil && s.deps.Left(ctx) == nil
}

// release takes the fence back. It is retained until the document proves it is
// gone or no longer this owner's.
func (s *Service) release(ctx context.Context, generation, revision uint64) connector.Recorded {
	s.retain(&retained{generation: generation, revision: revision})
	released := s.deps.Records.ReleaseCredential(ctx, generation, revision)
	if released.Status == Done || released.SourceChanged {
		s.retain(nil)
	} else {
		// A refusal may also mean the document moved on.
		s.owned(ctx)
	}
	return released
}

// complete retries the settlement of a key that is known to be saved, where the
// change that was fenced is repeated: the same key and the same tunnel, and the
// file still holds that key. Any other key takes the fence over, if it names it;
// otherwise it is refused and the fence stays.
func (s *Service) complete(ctx context.Context, held retained, command ConfigureCommand) Outcome {
	if command.Key == nil || command.TunnelID != held.tunnelID || command.Key.Digest() != held.digest {
		return s.supersede(ctx, held, command)
	}
	digest, stored, err := s.deps.Keys.Digest()
	if err != nil {
		return s.refused(ctx, codeStore)
	}
	if !stored || digest != held.digest {
		return s.supersede(ctx, held, command)
	}
	completed := s.deps.Records.CompleteCredential(ctx, held.tunnelID, held.generation, held.revision)
	if completed.Status == Done || completed.SourceChanged {
		s.retain(nil)
	} else {
		s.owned(ctx)
	}
	return s.unrecorded(ctx, completed)
}

// supersede puts a new key in the place of the retained one, as adopt does over a
// fence that nobody retains. A setup command here has named the fence.
func (s *Service) supersede(ctx context.Context, held retained, command ConfigureCommand) Outcome {
	if command.Setup == nil || command.Key == nil {
		return s.refused(ctx, codeRuntime)
	}
	return s.adopt(ctx, retained{generation: held.generation, revision: held.revision}, command.TunnelID, *command.Key)
}

// retunnel saves the tunnel beside the key that is already there.
func (s *Service) retunnel(ctx context.Context, tunnelID string) Outcome {
	stored, err := s.deps.Keys.Stored()
	if err != nil {
		return s.refused(ctx, codeStore)
	}
	if !stored {
		// The request is refused whether or not the absence can be noted.
		s.deps.Records.SaveCredential(ctx, connector.CredentialMissing)
		return s.refused(ctx, codeRequired)
	}
	if saved := s.deps.Records.SaveTunnel(ctx, tunnelID); saved.Status != Done {
		return s.passed(ctx, saved)
	}
	// The tunnel is saved: the step after it cannot read as refused.
	return s.unrecorded(ctx, s.deps.Records.SaveCredential(ctx, connector.CredentialStored))
}

// replace writes a new key behind the fence. The settings own that admission
// fence before the file can be replaced: a failure that the file's own bytes do
// not settle is an uncertain effect, not a known refusal or permission to submit
// the key again.
func (s *Service) replace(ctx context.Context, tunnelID string, key connector.Secret, binding *connector.KeyBinding) Outcome {
	before := s.deps.Records.Current(ctx)
	begun := s.deps.Records.BeginCredential(ctx, binding)
	if begun.Status != Done {
		// A failed readback may still have published the fence. When the document
		// is exactly the begin step's output, the key file never ran.
		if generation, revision, raised := raisedFence(before, begun.Document); raised {
			if released := s.release(ctx, generation, revision); released.Status != Done {
				return s.unrecorded(ctx, released)
			}
		}
		return s.passed(ctx, begun)
	}
	if begun.Document == nil {
		return s.unknown(ctx, codeCredential)
	}
	generation, revision := begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	switch err := s.deps.Keys.Store(key); {
	case errors.Is(err, repo.CredentialKept):
		// Only a failure over which the file provably holds the old key leaves
		// that key in place.
		if released := s.release(ctx, generation, revision); released.Status != Done {
			return s.unrecorded(ctx, released)
		}
		return s.refused(ctx, codeStore)
	case err != nil:
		return s.unknown(ctx, codeCredential)
	}
	return s.settle(ctx, retained{generation: generation, revision: revision, complete: true, digest: key.Digest(), tunnelID: tunnelID})
}

// settle completes the fence over a stored key, which is retained until then.
func (s *Service) settle(ctx context.Context, stored retained) Outcome {
	s.retain(&stored)
	completed := s.deps.Records.CompleteCredential(ctx, stored.tunnelID, stored.generation, stored.revision)
	if completed.Status == Done || completed.SourceChanged {
		s.retain(nil)
	}
	return s.unrecorded(ctx, completed)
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

// unrecorded answers a settlement that failed after the key or its fence was
// written: unknown, over the latest settings, whatever refused it. A code of
// its own stays only where it already reads as unknown.
func (s *Service) unrecorded(ctx context.Context, recorded connector.Recorded) Outcome {
	if recorded.Status == Done {
		return Outcome{Status: Done, Document: recorded.Document}
	}
	switch recorded.Code {
	case codeWrite, codeRuntime, codeCredential:
		return s.unknown(ctx, recorded.Code)
	}
	return s.unknown(ctx, codeCredential)
}

func (r *Recovery) same(other *Recovery) bool {
	if r == nil || other == nil {
		return r == other
	}
	if r.Generation != other.Generation || r.Revision != other.Revision || (r.TunnelID == nil) != (other.TunnelID == nil) {
		return false
	}
	return r.TunnelID == nil || *r.TunnelID == *other.TunnelID
}

// standing is the fence of a key change in the document as it is, whoever set
// it; nil where there is none, or where it is not the only thing unknown.
func (s *Service) standing(ctx context.Context) *retained {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return nil
	}
	record, err := settings.Held(current)
	if err != nil || !record.CredentialFenced() {
		return nil
	}
	return &retained{generation: record.Connector.Generation, revision: record.Revision}
}

// adopt puts a new key behind a fence whose own change nobody can finish any
// more, or whose key the owner gave up. The new key replaces what that one left,
// whatever it is, and nothing of the old change can still land, since the calls of a
// change end before its owner lets go of the gate or of the profile. The fence
// falls only over a file that is known to hold the new key.
func (s *Service) adopt(ctx context.Context, left retained, tunnelID string, key connector.Secret) Outcome {
	// The question for a client that was left takes its time, and the settings
	// may have moved on.
	if now := s.standing(ctx); now == nil || *now != left {
		return s.refused(ctx, codeStale)
	}
	err := s.deps.Keys.Store(key)
	if errors.Is(err, repo.CredentialKept) {
		// This attempt wrote nothing. The fence is the earlier change's and stays.
		return s.refused(ctx, codeStore)
	}
	// What was retained names the key the file held before.
	s.retain(nil)
	if err != nil {
		return s.unknown(ctx, codeCredential)
	}
	digest, stored, err := s.deps.Keys.Digest()
	if err != nil || !stored || digest != key.Digest() {
		return s.unknown(ctx, codeCredential)
	}
	left.complete, left.digest, left.tunnelID = true, digest, tunnelID
	return s.settle(ctx, left)
}

func (s *Service) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}

func (s *Service) retain(next *retained) {
	s.mu.lock()
	defer s.mu.unlock()
	s.retained = next
}
