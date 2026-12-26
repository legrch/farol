package execution

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// Readiness retains observations, never an effect/admission capability. Its
// private values cannot be synthesized from matching public journal fields.
type Readiness struct {
	request  release.HelperRequest
	recovery capability.HelperRecoveryPolicies
}

func expectedOperation(r release.HelperRequest) release.Operation {
	build := func(b release.HelperBuild) release.Build {
		return release.Build{Digest: b.Digest, Version: b.Version, BuildID: b.BuildID}
	}
	return release.Operation{ID: r.OperationID, Source: build(r.Source), Target: build(r.Target)}
}

// InspectInstallation completes application readiness using observation-only
// ports. It opens no route, acquires no lock, prepares no journal and consumes
// no mutation attempt. Native admission must independently precede Execute.
func InspectInstallation(ctx context.Context, request release.HelperRequest, observation client.HelperInstallationObservation, policies ...capability.HelperRecoveryPolicies) (*Readiness, error) {
	if ctx == nil || observation == nil {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	r := captureRequest(request)
	var policy capability.HelperRecoveryPolicies
	if len(policies) > 1 {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	if len(policies) == 1 {
		policy = policies[0]
	}
	o := &operation{ctx: ctx, request: r, observation: observation, phase: "refused"}
	journal := func() (*release.JournalView, error) {
		var v *release.JournalView
		err := o.call(false, func() error { var err error; v, err = observation.ReadJournal(ctx); return err })
		if err != nil {
			return nil, err
		}
		if v == nil || v.Revision == "" {
			return nil, o.refuse("journal_invalid")
		}
		copy := *v
		if v.Value != nil {
			value := *v.Value
			copy.Value = &value
			if value.Operation != expectedOperation(r) {
				return nil, o.refuse("journal_mismatch")
			}
		}
		return &copy, nil
	}
	first, err := journal()
	if err != nil {
		return nil, err
	}
	e, err := o.entries()
	if err != nil {
		return nil, err
	}
	switch r.Action {
	case "apply":
		if first.Value != nil || e.Previous.Present || e.Failed.Present || e.RejectedTarget.Present {
			return nil, o.refuse("operation_exists")
		}
		if !owned(e.App) {
			return nil, o.refuse("app_missing")
		}
		if expected := r.StagedIdentity; expected != (release.HelperIdentity{}) && expected != e.Staged.Identity {
			return nil, o.refuse("entry_replaced")
		}
		if !owned(e.Staged) {
			return nil, o.refuse("staged_missing")
		}
		if err := o.verify(client.EntryApp, r.Source); err != nil {
			return nil, err
		}
		if err := o.verify(client.EntryStaged, r.Target); err != nil {
			return nil, err
		}
		if e.App.Identity.Device != e.Staged.Identity.Device {
			return nil, o.refuse("exchange_unsupported")
		}
	case "recover":
		if first.Value == nil {
			return nil, o.refuse("journal_invalid")
		}
		o.phase = first.Value.Phase
		if r.Relaunch {
			if policy == nil {
				return nil, &Failure{Code: "recovery_policy_required", Phase: "refused", Internal: true}
			}
			recovery, err := policy.Observe(ctx, captureRequest(r), observation)
			if err != nil {
				return nil, err
			}
			if recovery == nil {
				return nil, &Failure{Code: "recovery_policy_required", Phase: "refused", Internal: true}
			}
			if err := recovery.Inspect(ctx); err != nil {
				return nil, err
			}
		}
	default:
		return nil, o.refuse("input")
	}
	after, err := o.entries()
	if err != nil {
		return nil, err
	}
	last, err := journal()
	if err != nil {
		return nil, err
	}
	if after != e {
		return nil, o.refuse("readiness_pair_changed")
	}
	if first.Revision != last.Revision || !sameJournalValue(first.Value, last.Value) {
		return nil, o.refuse("readiness_journal_changed")
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	return &Readiness{request: r, recovery: policy}, nil
}

// Recheck repeats the actual observations after continuation/Quit under the
// real admission; a successful comparison grants no native authority.
func (r *Readiness) Recheck(ctx context.Context, observation client.HelperInstallationObservation) error {
	if r == nil {
		return &Failure{Code: "readiness_required", Phase: "refused"}
	}
	_, err := InspectInstallation(ctx, r.request, observation, r.recovery)
	return err
}

func sameJournalValue(a, b *release.Journal) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
func sameHelperRequest(a, b release.HelperRequest) bool {
	if (a.RelaunchPresentation == nil) != (b.RelaunchPresentation == nil) || a.RelaunchPresentation != nil && *a.RelaunchPresentation != *b.RelaunchPresentation {
		return false
	}
	a.RelaunchPresentation, b.RelaunchPresentation = nil, nil
	if (a.InstallLocation == nil) != (b.InstallLocation == nil) || (a.Predecessor == nil) != (b.Predecessor == nil) || (a.LeaseIdentity == nil) != (b.LeaseIdentity == nil) {
		return false
	}
	if a.InstallLocation != nil && *a.InstallLocation != *b.InstallLocation || a.Predecessor != nil && *a.Predecessor != *b.Predecessor || a.LeaseIdentity != nil && *a.LeaseIdentity != *b.LeaseIdentity {
		return false
	}
	a.InstallLocation, b.InstallLocation = nil, nil
	a.Predecessor, b.Predecessor = nil, nil
	a.LeaseIdentity, b.LeaseIdentity = nil, nil
	return a == b
}
