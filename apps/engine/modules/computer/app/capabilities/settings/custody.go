package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Credentials is the connector record as the key's owner uses it: each change of the record is one change of the
// document's writer under the connector rule that decides it.
type Credentials struct{ Settings *Capability }

var _ capability.ConnectorRecords = Credentials{}

// Current is the document the owner shows, nil where it shows none.
func (r Credentials) Current(ctx context.Context) *document.Object {
	return presented(ctx, r.Settings)
}

func (r Credentials) change(ctx context.Context, change request.Change) connector.Recorded {
	return r.Settings.made(ctx, change, sourced)
}

// BeginCredential raises the fence, and is done only where the answer did.
func (r Credentials) BeginCredential(ctx context.Context, binding *connector.KeyBinding) connector.Recorded {
	return r.change(ctx, request.KeyBegun(binding))
}

// CompleteCredential settles the fence over the key that was stored.
func (r Credentials) CompleteCredential(ctx context.Context, tunnelID string, generation, revision uint64) connector.Recorded {
	return r.change(ctx, request.KeyCompleted(tunnelID, generation, revision))
}

// ReleaseCredential takes the fence back over a key that was never replaced.
func (r Credentials) ReleaseCredential(ctx context.Context, generation, revision uint64) connector.Recorded {
	return r.change(ctx, request.KeyReleased(generation, revision))
}

// SaveCredential notes what the key file holds.
func (r Credentials) SaveCredential(ctx context.Context, credential connector.Credential) connector.Recorded {
	return r.change(ctx, request.Credential(credential))
}

// SaveTunnel saves the tunnel ID.
func (r Credentials) SaveTunnel(ctx context.Context, tunnelID string) connector.Recorded {
	return r.change(ctx, request.Tunnel(tunnelID))
}
