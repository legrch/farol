// Package folder composes the owner's folder commands with the owners around
// them: the settings document's writer, the browsing contract and the delivery
// of a guarded edit.
package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Records is the folders of the settings document in its owner.
type Records struct{ Settings *app.Service }

// The resume withdraws a folder's check through the same record.
var (
	_ capability.FolderRecords = Records{}
	_ capability.ResumeChecks  = Records{}
)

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

func recorded(outcome app.Outcome) capability.Recorded {
	status, known := statuses[outcome.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: outcome.Code, Document: outcome.Document, SourceChanged: outcome.SourceChanged}
}

// unanswered: the owner answers every outcome as a result, so no answer says
// nothing about the file.
var unanswered = capability.Recorded{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}

func (r Records) change(ctx context.Context, command app.ChangeCommand) capability.Recorded {
	result, err := r.Settings.Change(ctx, command)
	if err != nil {
		return unanswered
	}
	return recorded(result.Outcome)
}

func ruled(rule func(settings.State) (settings.Delta, error)) app.ChangeCommand {
	return app.ChangeCommand{Rule: settings.Ruled(rule)}
}

// Add approves a folder.
func (r Records) Add(ctx context.Context, command settings.AddCommand) capability.Recorded {
	return r.change(ctx, ruled(func(s settings.State) (settings.Delta, error) { return settings.Add(s, command) }))
}

// Check records an access check of an approved folder.
func (r Records) Check(ctx context.Context, command settings.CheckCommand) capability.Recorded {
	return r.change(ctx, ruled(func(s settings.State) (settings.Delta, error) { return settings.Check(s, command) }))
}

// Bind binds a folder saved without identity.
func (r Records) Bind(ctx context.Context, command settings.BindCommand) capability.Recorded {
	return r.change(ctx, ruled(func(s settings.State) (settings.Delta, error) { return settings.Bind(s, command) }))
}

// Verify records a verification, over the asked revision where one is asked.
func (r Records) Verify(ctx context.Context, verification capability.FolderVerification) capability.Recorded {
	command := ruled(func(s settings.State) (settings.Delta, error) { return settings.Verify(s, verification.Command) })
	command.Revision = verification.Revision
	return r.change(ctx, command)
}

// Withdraw writes nothing where the observed evidence is already gone or the
// desktop's admission is closed.
func (r Records) Withdraw(ctx context.Context, observations []settings.Observation, closed bool) capability.Recorded {
	return r.change(ctx, app.ChangeCommand{Rule: settings.Withdrawal(observations), SkipUnchanged: true,
		Admit: func() bool { return !closed }})
}

// MarkUnknown records that an edit may have taken effect.
func (r Records) MarkUnknown(ctx context.Context, workspaceID string) capability.Recorded {
	return r.change(ctx, ruled(func(s settings.State) (settings.Delta, error) { return settings.MarkUnknown(s, workspaceID) }))
}

// ClearEdit acknowledges an edit of the historical journal.
func (r Records) ClearEdit(ctx context.Context, operationID string) capability.Recorded {
	result, err := r.Settings.Clear(ctx, app.ClearCommand{OperationID: operationID})
	if err != nil {
		return unanswered
	}
	return recorded(result.Outcome)
}

// ReleaseEdit ends the writer's hold of an admitted edit.
func (r Records) ReleaseEdit(ctx context.Context, operationID string) {
	// Releasing has no outcome of its own, and a hold that is not there is none.
	_, _ = r.Settings.Release(ctx, app.ReleaseCommand{OperationID: operationID})
}
