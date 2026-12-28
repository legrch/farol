package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Resumes is the settings owner as the automatic resume uses it: the one record
// the resume writes is the confirmed stop Farol made itself.
type Resumes struct {
	Settings *Service
	Now      func() time.Time
}

var _ capability.ResumeRecords = Resumes{}

// Current is the document the owner shows, nil where it shows none.
func (r Resumes) Current(ctx context.Context) *document.Object {
	return presented(ctx, r.Settings)
}

// Reread reads the file again for a write whose outcome is unknown.
func (r Resumes) Reread(ctx context.Context) *document.Object {
	// What the read makes publishable is published first. Where that is refused
	// or fails, the settings owner keeps what it then is.
	if _, err := r.Settings.Restore(ctx, RestoreCommand{}); err != nil {
		return nil
	}
	read, err := r.Settings.Reread(ctx, RereadQuery{})
	if err != nil {
		return nil
	}
	return read.Document
}

// Owed publishes an approval that a write left unpublished, where it may, and
// reports whether one still is.
func (r Resumes) Owed(ctx context.Context) bool {
	restored, err := r.Settings.Restore(ctx, RestoreCommand{})
	return err != nil || restored.Owed
}

// RecordDrained publishes the stop for an update or a check of Farol's own: a
// ready runtime stays saved, unreachable and owed back.
func (r Resumes) RecordDrained(ctx context.Context) capability.Recorded {
	now := stamp(r.Now())
	return made(ctx, r.Settings, ChangeCommand{Rule: settings.Recorded(
		func(s connector.Settings) (connector.Delta, error) {
			return connector.PublishStop(s, connector.Stop{Purpose: connector.StopForUpdate}, now)
		})}, said)
}
