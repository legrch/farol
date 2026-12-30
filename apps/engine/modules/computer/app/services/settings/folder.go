package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Folders is the folders of the settings document as the folders' owner records
// them.
type Folders struct{ Settings *Service }

// The resume withdraws a folder's check through the same record.
var (
	_ capability.FolderRecords = Folders{}
	_ capability.ResumeChecks  = Folders{}
)

// Current is the document the owner shows, nil where it shows none.
func (r Folders) Current(ctx context.Context) *document.Object {
	return presented(ctx, r.Settings)
}

func (r Folders) change(ctx context.Context, writer Writer) connector.Recorded {
	writer.Settings = r.Settings
	return writer.made(ctx, ChangeCommand{}, sourced)
}

func stateChange(rule func(settings.State) (settings.Delta, error)) Writer {
	return Writer{Rule: settings.Ruled(rule)}
}

// Add approves a folder.
func (r Folders) Add(ctx context.Context, command settings.AddCommand) connector.Recorded {
	return r.change(ctx, stateChange(func(s settings.State) (settings.Delta, error) { return settings.Add(s, command) }))
}

// Check records an access check of an approved folder.
func (r Folders) Check(ctx context.Context, command settings.CheckCommand) connector.Recorded {
	return r.change(ctx, stateChange(func(s settings.State) (settings.Delta, error) { return settings.Check(s, command) }))
}

// Bind binds a folder saved without identity.
func (r Folders) Bind(ctx context.Context, command settings.BindCommand) connector.Recorded {
	return r.change(ctx, stateChange(func(s settings.State) (settings.Delta, error) { return settings.Bind(s, command) }))
}

// Verify records a verification, over the asked revision where one is asked.
func (r Folders) Verify(ctx context.Context, verification capability.FolderVerification) connector.Recorded {
	writer := stateChange(func(s settings.State) (settings.Delta, error) { return settings.Verify(s, verification.Command) })
	writer.Settings = r.Settings
	return writer.made(ctx, ChangeCommand{Revision: verification.Revision}, sourced)
}

// Withdraw writes nothing where the observed evidence is already gone or the
// desktop's admission is closed.
func (r Folders) Withdraw(ctx context.Context, observations []settings.Observation, closed bool) connector.Recorded {
	return r.change(ctx, Writer{Rule: settings.Withdrawal(observations), SkipUnchanged: true,
		Admit: func() bool { return !closed }})
}

// MarkUnknown records that an edit may have taken effect.
func (r Folders) MarkUnknown(ctx context.Context, workspaceID string) connector.Recorded {
	return r.change(ctx, stateChange(func(s settings.State) (settings.Delta, error) { return settings.MarkUnknown(s, workspaceID) }))
}

// ClearEdit acknowledges an edit of the historical journal.
func (r Folders) ClearEdit(ctx context.Context, operationID string) connector.Recorded {
	result, err := r.Settings.Clear(ctx, ClearCommand{OperationID: operationID})
	if err != nil {
		return unanswered
	}
	return sourced(result.Outcome)
}

// ReleaseEdit ends the writer's hold of an admitted edit.
func (r Folders) ReleaseEdit(ctx context.Context, operationID string) {
	// Releasing has no outcome of its own, and a hold that is not there is none.
	_, _ = r.Settings.Release(ctx, ReleaseCommand{OperationID: operationID})
}
