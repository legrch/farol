package custody

import (
	"cmp"
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// Setup is a change made as part of saving and connecting: it names the
// recovery it means to settle, or none.
type Setup struct{ Recovery *Recovery }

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

// runtimeUnknown is a connector process of unknown outcome.
func runtimeUnknown(record connector.Settings) bool {
	runtime := record.Connector.Runtime
	return runtime != nil && runtime.State == connector.RuntimeUnknown
}

func (s *Service) configure(ctx context.Context, command ConfigureCommand) Outcome {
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
		if runtimeUnknown(record) || record.Connect.OutcomeUnknown && held == nil && left == nil {
			return s.refused(ctx, codeRuntime)
		}
	}
	switch {
	case s.deps.Process.Unresolved(ctx):
		return s.refused(ctx, codeRuntime)
	case s.deps.Process.Running(ctx):
		return s.refused(ctx, codeRunning)
	}
	if left != nil {
		return s.adopt(ctx, *left, command.TunnelID, *command.Key)
	}
	if held != nil && held.complete {
		return s.complete(ctx, *held, command)
	}
	if held != nil {
		if released := s.release(ctx, held.generation, held.revision); released.Status != Done {
			return s.unrecorded(ctx, released)
		}
	}
	if command.Key == nil {
		return s.retunnel(ctx, command.TunnelID)
	}
	return s.replace(ctx, command.TunnelID, *command.Key)
}

// release takes the fence back. It is retained until the document proves it is
// gone or no longer this owner's.
func (s *Service) release(ctx context.Context, generation, revision uint64) capability.Recorded {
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

// complete retries the settlement of a key that is known to be saved. The
// retry must repeat the change that was fenced: the same key and the same
// tunnel, and the file must still hold that key. Anything else is refused and
// the fence stays.
func (s *Service) complete(ctx context.Context, held retained, command ConfigureCommand) Outcome {
	if command.Key == nil || command.TunnelID != held.tunnelID || command.Key.Digest() != held.digest {
		return s.refused(ctx, codeRuntime)
	}
	digest, stored, err := s.deps.Keys.Digest()
	if err != nil {
		return s.refused(ctx, codeStore)
	}
	if !stored || digest != held.digest {
		return s.refused(ctx, codeRuntime)
	}
	completed := s.deps.Records.CompleteCredential(ctx, held.tunnelID, held.generation, held.revision)
	if completed.Status == Done || completed.SourceChanged {
		s.retain(nil)
	} else {
		s.owned(ctx)
	}
	return s.unrecorded(ctx, completed)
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
// fence before the file can be replaced: a failed sync after the rename is an
// uncertain effect, not a known refusal or permission to submit the key again.
func (s *Service) replace(ctx context.Context, tunnelID string, key connector.Secret) Outcome {
	before := s.deps.Records.Current(ctx)
	begun := s.deps.Records.BeginCredential(ctx)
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
		// Only a failure the file proves happened before its rename leaves the
		// old key in place.
		if released := s.release(ctx, generation, revision); released.Status != Done {
			return s.unrecorded(ctx, released)
		}
		return s.refused(ctx, codeStore)
	case err != nil:
		return s.unknown(ctx, codeCredential)
	}
	return s.settle(ctx, retained{generation: generation, revision: revision, complete: true, digest: key.Digest(), tunnelID: tunnelID})
}

// adopt puts a new key behind a fence whose own change nobody can finish any
// more: which key that one left is not known. The new key replaces it whatever
// it is, and nothing of the old change can still land, since the calls of a
// change end before its owner lets go of the gate or of the profile. The fence
// falls only over a file that is known to hold the new key.
func (s *Service) adopt(ctx context.Context, left retained, tunnelID string, key connector.Secret) Outcome {
	// A client an earlier core left would go on with the old key.
	if !s.deps.Process.Absent(ctx) {
		return s.refused(ctx, codeBusy)
	}
	switch err := s.deps.Keys.Store(key); {
	case errors.Is(err, repo.CredentialKept):
		// This attempt wrote nothing. The fence is the earlier change's and stays.
		return s.refused(ctx, codeStore)
	case err != nil:
		return s.unknown(ctx, codeCredential)
	}
	digest, stored, err := s.deps.Keys.Digest()
	if err != nil || !stored || digest != key.Digest() {
		return s.unknown(ctx, codeCredential)
	}
	left.complete, left.digest, left.tunnelID = true, digest, tunnelID
	return s.settle(ctx, left)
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
func (s *Service) unrecorded(ctx context.Context, recorded capability.Recorded) Outcome {
	if recorded.Status == Done {
		return s.done(ctx)
	}
	switch recorded.Code {
	case codeWrite, codeRuntime, codeCredential:
		return s.unknown(ctx, recorded.Code)
	}
	return s.unknown(ctx, codeCredential)
}
