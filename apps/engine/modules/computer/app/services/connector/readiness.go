package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CheckReadiness is what a connection check asks before an attempt is recorded:
// the saved settings of the build BuildID, the connector process and the claims
// that consumed a challenge.
type CheckReadiness struct {
	Records capability.CheckRecords
	Process capability.CheckProcess
	Claims  capability.CheckClaims
	// Recovered is what this launch concluded of the execution fence. A Full check
	// asks it; a Ping needs a connector that runs, which none does before that.
	Recovered capability.LaunchRecovery
	// Attachments records the proof of a verified Ping.
	Attachments capability.CheckAttachments
	BuildID     string
}

// Judges makes this owner refuse a check that the connector cannot carry or
// answer, and choose the folder a check is for. Composition calls it once, before
// the owner serves; an owner it was not called on takes the folder from the
// desktop.
func (o *ConnectionCheckOwner) Judges(readiness CheckReadiness) { o.readiness = &readiness }

// begin is asked before anything of the attempt id is recorded, and answers why a
// new attempt may not begin. A known id is only read again, whatever holds now.
func (o *ConnectionCheckOwner) begin(ctx context.Context, id string) error {
	r := o.readiness
	if r == nil {
		return nil
	}
	if _, known, err := o.store.CheckStatus(ctx, id); err != nil || known {
		return err
	}
	held, current, err := o.judged(ctx, r.Records.Current(ctx), false)
	if err != nil {
		return err
	}
	spent := current.ProofUnconfirmed
	if !current.ProofCurrent && !spent {
		// A message may carry it already and wait for its answer.
		if spent, err = r.Claims.Claimed(current.ChallengeDigest); err != nil {
			return check.CheckUnreadable
		}
	}
	return held.Confirmable(check.CheckEvidence{ChallengeSHA256: current.ChallengeDigest, Spent: spent,
		Proved: current.ProofCurrent, WorkspaceID: current.ProofWorkspaceID})
}

// judged is the part that every check shares, a Ping and a Full check: the first
// cause that keeps the connector from carrying a check over the settings shown, or
// else those settings and what the connector says it holds, over a renewed
// approval. unresolved adds what only the caller waits for.
func (o *ConnectionCheckOwner) judged(ctx context.Context, shown *document.Object, unresolved bool) (check.Settings, ConnectionCheckBinding, error) {
	r := o.readiness
	held, err := heldIn(shown)
	if err != nil {
		return check.Settings{}, ConnectionCheckBinding{}, err
	}
	facts := check.SavedCheckFacts(held, r.BuildID)
	facts.Running = r.Process.Serving(ctx)
	facts.Unresolved = facts.Unresolved || unresolved || r.Process.Unconfirmed(ctx)
	if err = facts.Refusal(); err != nil {
		return check.Settings{}, ConnectionCheckBinding{}, err
	}
	current, err := o.native.CurrentConnectionCheck(ctx)
	if err != nil {
		// A connector that cannot say what it holds now carries nothing.
		return check.Settings{}, ConnectionCheckBinding{}, check.CheckUnreadable
	}
	return held, current, nil
}

// folder is the folder a check is for, empty for none: the one the settings
// name, with those settings, or asked and none where no settings are composed.
func (r *CheckReadiness) folder(ctx context.Context, asked string) (string, *check.Settings, error) {
	if r == nil {
		return asked, nil, nil
	}
	held, err := r.settings(ctx)
	return folderOf(held), &held, err
}

func (r *CheckReadiness) settings(ctx context.Context) (check.Settings, error) {
	return heldIn(r.Records.Current(ctx))
}

func heldIn(shown *document.Object) (check.Settings, error) {
	if shown == nil {
		return check.Settings{}, check.CheckUnreadable
	}
	held, err := settings.Held(shown)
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
