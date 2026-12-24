// Package authority composes the owner of a change of the Computer's authority
// with the settings document's owner and the folder continuity: the stopped
// document is one turn of that writer, under the rule that stops a connector.
package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Records is the settings owner as a change of the authority uses it.
type Records struct{ Settings *app.Service }

var _ capability.AuthorityRecords = Records{}

// Current is the document the owner shows, nil where it shows none.
func (r Records) Current(ctx context.Context) *document.Object {
	shown, err := r.Settings.Snapshot(ctx, app.SnapshotQuery{})
	if err != nil {
		return nil
	}
	return shown.Document
}

// Missed counts the refused command as the owner's change it would have been.
func (r Records) Missed(ctx context.Context) {
	// Miss answers no error: it holds what it cannot compare.
	_, _ = r.Settings.Miss(app.ByOwner(ctx), app.MissCommand{})
}

var statuses = map[app.Status]capability.RecordStatus{
	app.Done: capability.RecordDone, app.Refused: capability.RecordRefused, app.Unknown: capability.RecordUnknown,
}

// Stop is the owner's stop turn under the publication of an owner's stop over
// the selected revision.
func (r Records) Stop(ctx context.Context, stopped capability.StoppedPublication) (capability.Recorded, journal.StopSettingsReceipt) {
	revision := stopped.Selection.ExpectedRevision
	at := stopped.At.UTC().Format("2006-01-02T15:04:05.000Z")
	result, err := r.Settings.Stop(ctx, app.StopCommand{
		Selection: stopped.Selection, Admit: stopped.Admit, Current: stopped.Current,
		Rule: settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
			return connector.PublishStop(s, connector.Stop{Purpose: connector.StopRequested, Revision: &revision}, at)
		}),
	})
	if err != nil {
		// The owner answers every outcome as a result: no answer says nothing
		// about the file.
		return capability.Recorded{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}, journal.StopSettingsReceipt{}
	}
	status, known := statuses[result.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: result.Code, Document: result.Document}, result.Receipt
}
