package custody

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// release takes the fence back. It is retained until the document proves it is
// gone or no longer this owner's.
func (c *Capability) release(ctx context.Context, generation, revision uint64) connector.Recorded {
	c.retain(&retained{
		generation: generation,
		revision:   revision,
	})
	released := c.deps.Records.Record(ctx, request.KeyReleased(generation, revision))
	if released.Status == connector.RecordDone || released.SourceChanged {
		c.retain(nil)
	} else {
		// A refusal may also mean the document moved on.
		c.owned(ctx)
	}
	return released
}

// complete retries the settlement of a key that is known to be saved, where the
// change that was fenced is repeated: the same key and the same tunnel, and the
// file still holds that key. Any other key takes the fence over, if it names it;
// otherwise it is refused and the fence stays.
func (c *Capability) complete(ctx context.Context, held retained, named bool, tunnelID string, key *connector.Secret) capabilityport.KeyAnswer {
	if key == nil || tunnelID != held.tunnelID || key.Digest() != held.digest {
		return c.supersede(ctx, held, named, tunnelID, key)
	}
	digest, err := c.deps.Keys.DigestCredential()
	if err != nil {
		return c.refused(ctx, codeStore)
	}
	if digest == nil || *digest != held.digest {
		return c.supersede(ctx, held, named, tunnelID, key)
	}
	completed := c.deps.Records.Record(ctx, request.KeyCompleted(held.tunnelID, held.generation, held.revision))
	if completed.Status == connector.RecordDone || completed.SourceChanged {
		c.retain(nil)
	} else {
		c.owned(ctx)
	}
	return c.unrecorded(ctx, completed)
}

// supersede puts a new key in the place of the retained one, as adopt does over a
// fence that nobody retains. A setup command here has named the fence.
func (c *Capability) supersede(ctx context.Context, held retained, named bool, tunnelID string, key *connector.Secret) capabilityport.KeyAnswer {
	if !named || key == nil {
		return c.refused(ctx, codeRuntime)
	}
	return c.adopt(ctx, retained{
		generation: held.generation,
		revision:   held.revision,
	}, tunnelID, *key)
}

// standing is the fence of a key change in the document as it is, whoever set
// it; nil where there is none, or where it is not the only thing unknown.
func (c *Capability) standing(ctx context.Context) *retained {
	current := c.deps.Records.Current(ctx)
	if current == nil {
		return nil
	}
	record, err := settings.Held(current)
	if err != nil || !record.CredentialFenced() {
		return nil
	}
	return &retained{
		generation: record.Connector.Generation,
		revision:   record.Revision,
	}
}

// adopt puts a new key behind a fence whose own change nobody can finish any
// more, or whose key the owner gave up. The new key replaces what that one left,
// whatever it is, and nothing of the old change can still land, since the calls of a
// change end before its owner lets go of the gate or of the profile. The fence
// falls only over a file that is known to hold the new key.
func (c *Capability) adopt(ctx context.Context, left retained, tunnelID string, key connector.Secret) capabilityport.KeyAnswer {
	// The question for a client that was left takes its time, and the settings
	// may have moved on.
	if now := c.standing(ctx); now == nil || *now != left {
		return c.refused(ctx, codeStale)
	}
	err := c.deps.Keys.SaveCredential(key)
	if errors.Is(err, repoport.CredentialKept) {
		// This attempt wrote nothing. The fence is the earlier change's and stays.
		return c.refused(ctx, codeStore)
	}
	// What was retained names the key the file held before.
	c.retain(nil)
	if err != nil {
		return c.unknown(ctx, codeCredential)
	}
	digest, err := c.deps.Keys.DigestCredential()
	if err != nil || digest == nil || *digest != key.Digest() {
		return c.unknown(ctx, codeCredential)
	}
	left.complete, left.digest, left.tunnelID = true, *digest, tunnelID
	return c.settle(ctx, left)
}
