package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Starts is the connector record as a start uses it: each record of a start is
// one change of the document's writer, under the connector rule that decides it.
type Starts struct{ Settings *Service }

var _ capability.StartRecords = Starts{}

// Current is the document the owner shows, nil where it shows none.
func (r Starts) Current(ctx context.Context) *document.Object {
	return presented(ctx, r.Settings)
}

// Withheld is what the owner shows of a change that is not known as saved. What
// it cannot show serves nothing either.
func (r Starts) Withheld(ctx context.Context) bool {
	shown, err := r.Settings.Snapshot(ctx, SnapshotQuery{})
	return err != nil || shown.Withheld
}

func (r Starts) change(ctx context.Context, rule func(connector.Settings) (connector.Delta, error)) connector.Recorded {
	return made(ctx, r.Settings, ChangeCommand{Rule: settings.Recorded(rule)}, said)
}

// Stopped withdraws the live records of a stopped connector.
func (r Starts) Stopped(ctx context.Context, stop connector.Stop, at time.Time) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, stop, stamp(at))
	})
}

// Settled publishes the stop of a connector whose runtime was of unknown
// outcome, for a caller that knows that its tunnel client has ended.
func (r Starts) Settled(ctx context.Context) connector.Recorded {
	result, err := r.Settings.Settle(ctx, SettleCommand{})
	if err != nil {
		return unanswered
	}
	return said(result.Outcome)
}

// Runtime saves what a start saw.
func (r Starts) Runtime(ctx context.Context, observed connector.RuntimeObservation, at time.Time) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.ObserveRuntime(s, observed, stamp(at))
	})
}

// Challenge saves the one-time challenge of a ready runtime.
func (r Starts) Challenge(ctx context.Context, request connector.ChallengeRequest, at time.Time) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.PrepareChallenge(s, request, stamp(at))
	})
}

// CredentialMissing notes that the key file holds no key.
func (r Starts) CredentialMissing(ctx context.Context) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, connector.CredentialMissing)
	})
}

// App saves the owner's ChatGPT app choice.
func (r Starts) App(ctx context.Context, selection connector.AppSelection) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectApp(s, selection)
	})
}

// SaveClient admits discovery only over the revision the probe began on.
func (r Starts) SaveClient(ctx context.Context, selection connector.ClientSelection, revision uint64) connector.Recorded {
	return made(ctx, r.Settings, ChangeCommand{Revision: &revision, Rule: settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, selection, stamp(r.Settings.deps.Now()))
	})}, said)
}

// Client saves the chosen tunnel client.
func (r Starts) Client(ctx context.Context, selection connector.ClientSelection, at time.Time) connector.Recorded {
	return r.change(ctx, func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, selection, stamp(at))
	})
}
