// Package custody is the connector key's owner as the desktop reaches it: the
// computer.custody.* methods, the desktop's own facts a command needs, and the
// settings document's owner as its record, where each change of the connector
// record is one change of that writer under the connector rule that decides it.
package custody

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Records is the connector record in the settings owner.
type Records struct{ Settings *app.Service }

var _ capability.ConnectorRecords = Records{}

// Current is the document the owner shows, nil where it shows none.
func (r Records) Current(ctx context.Context) *document.Object {
	shown, err := r.Settings.Snapshot(ctx, app.SnapshotQuery{})
	if err != nil {
		return nil
	}
	return shown.Document
}

var statuses = map[app.Status]capability.RecordStatus{
	app.Done: capability.RecordDone, app.Refused: capability.RecordRefused, app.Unknown: capability.RecordUnknown,
}

func (r Records) change(ctx context.Context, command app.ChangeCommand) capability.Recorded {
	result, err := r.Settings.Change(ctx, command)
	if err != nil {
		// The owner answers every outcome as a result: no answer says nothing
		// about the file.
		return capability.Recorded{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}
	}
	status, known := statuses[result.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: result.Code, Document: result.Document, SourceChanged: result.SourceChanged}
}

func rule(change func(connector.Settings) (connector.Delta, error)) app.ChangeCommand {
	return app.ChangeCommand{Rule: settings.Recorded(change)}
}

// BeginCredential raises the fence, and is done only where the answer did.
func (r Records) BeginCredential(ctx context.Context) capability.Recorded {
	command := rule(connector.BeginCredential)
	command.Holds = func(next, before *document.Object) bool {
		return next.Flag("setup.connect.outcomeUnknown") &&
			next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
	}
	return r.change(ctx, command)
}

// CompleteCredential settles the fence over the key that was stored.
func (r Records) CompleteCredential(ctx context.Context, tunnelID string, generation, revision uint64) capability.Recorded {
	command := rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.CompleteCredential(s, tunnelID, generation, &revision)
	})
	command.Settle = true
	return r.change(ctx, command)
}

// ReleaseCredential takes the fence back over a key that was never replaced.
func (r Records) ReleaseCredential(ctx context.Context, generation, revision uint64) capability.Recorded {
	command := rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.ReleaseCredential(s, generation, revision)
	})
	command.Settle = true
	return r.change(ctx, command)
}

// SaveCredential notes what the key file holds.
func (r Records) SaveCredential(ctx context.Context, credential connector.Credential) capability.Recorded {
	return r.change(ctx, rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, credential)
	}))
}

// SaveTunnel saves the tunnel ID.
func (r Records) SaveTunnel(ctx context.Context, tunnelID string) capability.Recorded {
	return r.change(ctx, rule(func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectTunnel(s, tunnelID)
	}))
}

// MarkPending records the app check before it is sent.
func (r Records) MarkPending(ctx context.Context, scope connector.AppScope, separate *connector.SeparateScope) capability.Recorded {
	return r.change(ctx, app.ChangeCommand{Rule: settings.MarkPending(scope, separate)})
}

// ClearPending withdraws the mark of an attempt that stopped before sending.
func (r Records) ClearPending(ctx context.Context, expected connector.PendingExpectation) capability.Recorded {
	command := rule(func(s connector.Settings) (connector.Delta, error) { return connector.ClearPending(s, expected) })
	command.Proven = true
	return r.change(ctx, command)
}

// Attach records the answered challenge, which proves what became of the check.
func (r Records) Attach(ctx context.Context, proof connector.AttachmentProof, at time.Time) capability.Recorded {
	now := at.UTC().Format("2006-01-02T15:04:05.000Z")
	command := rule(func(s connector.Settings) (connector.Delta, error) { return connector.Attach(s, proof, now) })
	// The selection may have moved since the proof was read: the writer asks in
	// its own turn.
	command.Require = func(d *document.Object) bool {
		held, err := settings.Held(d)
		return err == nil && held.Computer.Selected(proof.WorkspaceID)
	}
	command.Proven = true
	return r.change(ctx, command)
}
