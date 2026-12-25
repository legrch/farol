// Package resume composes the automatic resume with the settings document's
// owner: the one record it writes is the confirmed stop Farol made itself.
package resume

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Records is the settings owner as the resume uses it.
type Records struct {
	Settings *app.Service
	Now      func() time.Time
}

var _ capability.ResumeRecords = Records{}

// Current is the document the owner shows, nil where it shows none.
func (r Records) Current(ctx context.Context) *document.Object {
	shown, err := r.Settings.Snapshot(ctx, app.SnapshotQuery{})
	if err != nil {
		return nil
	}
	return shown.Document
}

// Reread reads the file again for a write whose outcome is unknown.
func (r Records) Reread(ctx context.Context) *document.Object {
	// What the read makes publishable is published first. Where that is refused
	// or fails, the settings owner keeps what it then is.
	if _, err := r.Settings.Restore(ctx, app.RestoreCommand{}); err != nil {
		return nil
	}
	read, err := r.Settings.Reread(ctx, app.RereadQuery{})
	if err != nil {
		return nil
	}
	return read.Document
}

// Owed publishes an approval that a write left unpublished, where it may, and
// reports whether one still is.
func (r Records) Owed(ctx context.Context) bool {
	restored, err := r.Settings.Restore(ctx, app.RestoreCommand{})
	return err != nil || restored.Owed
}

var statuses = map[app.Status]capability.RecordStatus{
	app.Done: capability.RecordDone, app.Refused: capability.RecordRefused, app.Unknown: capability.RecordUnknown,
}

// RecordDrained publishes the stop for an update or a check of Farol's own: a
// ready runtime stays saved, unreachable and owed back.
func (r Records) RecordDrained(ctx context.Context) capability.Recorded {
	now := r.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	result, err := r.Settings.Change(ctx, app.ChangeCommand{Rule: settings.Recorded(
		func(s connector.Settings) (connector.Delta, error) {
			return connector.PublishStop(s, connector.Stop{Purpose: connector.StopForUpdate}, now)
		})})
	if err != nil {
		// The owner answers every outcome as a result: no answer says nothing
		// about the file.
		return capability.Recorded{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}
	}
	status, known := statuses[result.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: result.Code, Document: result.Document}
}
