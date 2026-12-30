package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Credentials is the connector record as the key's owner uses it: each change of the record is one change of the
// document's writer under the connector rule that decides it.
type Credentials struct{ Settings *Service }

var _ capability.ConnectorRecords = Credentials{}

// Current is the document the owner shows, nil where it shows none.
func (r Credentials) Current(ctx context.Context) *document.Object {
	return presented(ctx, r.Settings)
}

func (r Credentials) change(ctx context.Context, writer Writer) connector.Recorded {
	writer.Settings = r.Settings
	return writer.made(ctx, ChangeCommand{}, sourced)
}

func rule(change func(connector.Settings) (connector.Delta, error)) Writer {
	return Writer{Rule: settings.Recorded(change)}
}

// BeginCredential raises the fence, and is done only where the answer did.
func (r Credentials) BeginCredential(ctx context.Context, binding *connector.KeyBinding) connector.Recorded {
	writer := rule(connector.BeginCredential)
	writer.Settings = r.Settings
	command := ChangeCommand{}
	if binding != nil {
		command.Revision = &binding.Revision
		writer.Require = func(current *document.Object) bool {
			return current.Text("computer.computerId") == binding.ComputerID
		}
	}
	writer.Holds = func(next, before *document.Object) bool {
		return next.Flag("setup.connect.outcomeUnknown") &&
			next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
	}
	return writer.made(ctx, command, sourced)
}

// CompleteCredential settles the fence over the key that was stored.
func (r Credentials) CompleteCredential(ctx context.Context, tunnelID string, generation, revision uint64) connector.Recorded {
	writer := rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.CompleteCredential(s, tunnelID, generation, &revision)
	})
	writer.Settle = true
	return r.change(ctx, writer)
}

// ReleaseCredential takes the fence back over a key that was never replaced.
func (r Credentials) ReleaseCredential(ctx context.Context, generation, revision uint64) connector.Recorded {
	writer := rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.ReleaseCredential(s, generation, revision)
	})
	writer.Settle = true
	return r.change(ctx, writer)
}

// SaveCredential notes what the key file holds.
func (r Credentials) SaveCredential(ctx context.Context, credential connector.Credential) connector.Recorded {
	return r.change(ctx, rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, credential)
	}))
}

// SaveTunnel saves the tunnel ID.
func (r Credentials) SaveTunnel(ctx context.Context, tunnelID string) connector.Recorded {
	return r.change(ctx, rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectTunnel(s, tunnelID)
	}))
}
