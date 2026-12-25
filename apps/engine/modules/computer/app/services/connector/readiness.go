package connector

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CheckReadiness is what a connection check asks before an attempt is recorded:
// the saved settings of the build BuildID and the connector process.
type CheckReadiness struct {
	Records capability.CheckRecords
	Process capability.CheckProcess
	BuildID string
	Now     func() time.Time
	NewID   func() string
}

// Judges makes this owner refuse a check that the connector cannot carry, choose
// the folder a check is for and make the challenge that a check without a proof
// needs. Composition calls it once, before the owner serves; an owner it was not
// called on takes both from the desktop.
func (o *ConnectionCheckOwner) Judges(readiness CheckReadiness) { o.readiness = &readiness }

// begin is asked before anything of the attempt id is recorded. It answers why a
// new attempt may not begin, or the challenge that has to be made for it, nil
// where none has. A known id is only read again, whatever holds now.
func (o *ConnectionCheckOwner) begin(ctx context.Context, id string) (*check.ChallengeRequest, error) {
	r := o.readiness
	if r == nil {
		return nil, nil
	}
	if _, known, err := o.store.CheckStatus(ctx, id); err != nil || known {
		return nil, err
	}
	held, err := r.settings(ctx)
	if err != nil {
		return nil, err
	}
	facts := check.SavedCheckFacts(held, r.BuildID)
	facts.Running = r.Process.Running(ctx)
	facts.Unresolved = facts.Unresolved || r.Process.Unconfirmed(ctx)
	if err = facts.Refusal(); err != nil {
		return nil, err
	}
	// What the connector cannot say now, the preparation refuses.
	current, err := o.native.CurrentConnectionCheck(ctx)
	switch {
	case err != nil:
		return nil, nil
	case current.ProofCurrent && current.ProofWorkspaceID != folderOf(held):
		return nil, check.CheckOwnerChanged
	case current.ProofCurrent || held.Connector.Challenged():
		return nil, nil
	}
	runtime := held.Connector.Runtime
	return &check.ChallengeRequest{Challenge: r.NewID(), RuntimeGeneration: runtime.RuntimeGeneration,
		ComputerGeneration: runtime.ComputerGeneration, BuildID: runtime.BuildID}, nil
}

// challenge saves the challenge begin asked for. One that was not saved is not in
// the document, and the desktop prepares nothing without it.
func (r *CheckReadiness) challenge(ctx context.Context, request *check.ChallengeRequest) {
	if request != nil {
		_ = r.Records.Challenge(ctx, *request, r.Now())
	}
}

// folder is the folder a check is for, empty for none: the one the settings
// name, or asked where no settings are composed.
func (r *CheckReadiness) folder(ctx context.Context, asked string) (string, error) {
	if r == nil {
		return asked, nil
	}
	held, err := r.settings(ctx)
	return folderOf(held), err
}

func (r *CheckReadiness) settings(ctx context.Context) (check.Settings, error) {
	current := r.Records.Current(ctx)
	if current == nil {
		return check.Settings{}, check.CheckUnreadable
	}
	held, err := settings.Held(current)
	if err != nil {
		return check.Settings{}, check.CheckUnreadable
	}
	return held, nil
}

func folderOf(held check.Settings) string {
	if folder := held.Computer.CheckFolder(); folder != nil {
		return *folder
	}
	return ""
}
