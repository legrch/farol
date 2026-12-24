// Package start composes the connector's start owner with the settings
// document's owner: each record of a start is one change of that writer, under
// the connector rule that decides it.
package start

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

var _ capability.StartRecords = Records{}

// Current is the document the owner shows, nil where it shows none.
func (r Records) Current(ctx context.Context) *document.Object {
	shown, err := r.Settings.Snapshot(ctx, app.SnapshotQuery{})
	if err != nil {
		return nil
	}
	return shown.Document
}

// Withheld is what the owner shows of a change that is not known as saved. What
// it cannot show serves nothing either.
func (r Records) Withheld(ctx context.Context) bool {
	shown, err := r.Settings.Snapshot(ctx, app.SnapshotQuery{})
	return err != nil || shown.Withheld
}

var statuses = map[app.Status]capability.RecordStatus{
	app.Done: capability.RecordDone, app.Refused: capability.RecordRefused, app.Unknown: capability.RecordUnknown,
}

func (r Records) change(ctx context.Context, rule func(connector.Settings) (connector.Delta, error)) capability.Recorded {
	result, err := r.Settings.Change(ctx, app.ChangeCommand{Rule: settings.Recorded(rule)})
	if err != nil {
		return unanswered
	}
	return recorded(result.Outcome)
}

// unanswered is a call the owner answered nothing to. It answers every outcome
// as a result, so no answer says nothing about the file.
var unanswered = capability.Recorded{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}

func recorded(outcome app.Outcome) capability.Recorded {
	status, known := statuses[outcome.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: outcome.Code, Document: outcome.Document}
}

func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

// Stopped withdraws the live records of a stopped connector.
func (r Records) Stopped(ctx context.Context, stop connector.Stop, at time.Time) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, stop, stamp(at))
	})
}

// Settled publishes the stop of a connector whose runtime was of unknown
// outcome, for a caller that knows that its tunnel client has ended.
func (r Records) Settled(ctx context.Context) capability.Recorded {
	result, err := r.Settings.Settle(ctx, app.SettleCommand{})
	if err != nil {
		return unanswered
	}
	return recorded(result.Outcome)
}

// Runtime saves what a start saw.
func (r Records) Runtime(ctx context.Context, observed connector.RuntimeObservation, at time.Time) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.ObserveRuntime(s, observed, stamp(at))
	})
}

// Challenge saves the one-time challenge of a ready runtime.
func (r Records) Challenge(ctx context.Context, request connector.ChallengeRequest, at time.Time) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.PrepareChallenge(s, request, stamp(at))
	})
}

// CredentialMissing notes that the key file holds no key.
func (r Records) CredentialMissing(ctx context.Context) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, connector.CredentialMissing)
	})
}

// App saves the owner's ChatGPT app choice.
func (r Records) App(ctx context.Context, selection connector.AppSelection) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectApp(s, selection)
	})
}

// Client saves the chosen tunnel client.
func (r Records) Client(ctx context.Context, selection connector.ClientSelection, at time.Time) capability.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, selection, stamp(at))
	})
}
