package execution

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// AdmittedRuntime is the existing installation runtime plus its read-only
// projection. Supplying it is trusted composition, never a grant from readiness.
type AdmittedRuntime interface {
	client.HelperInstallationRuntime
	client.HelperInstallationObservation
}

// Milestone composes existing policy owners for one immutable parsed request.
// It does not own transport, authenticate a launcher, acquire locks, infer Quit,
// create a journal admission, or turn a terminal value into startup proof.
// Copies share the single consumed execution attempt across all three actions.
type Milestone struct {
	request  release.HelperRequest
	attempt  chan struct{}
	recovery capability.HelperRecoveryPolicies
}

func NewMilestone(ctx context.Context, r release.HelperRequest, recovery ...capability.HelperRecoveryPolicies) (*Milestone, error) {
	if ctx == nil {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	if err := ctx.Err(); err != nil {
		return nil, &Failure{Code: "canceled", Phase: "refused", Cause: err}
	}
	if r.Action != "apply" && r.Action != "recover" && r.Action != "rollback" {
		return nil, &Failure{Code: "input", Phase: "refused"}
	}
	if len(recovery) > 1 {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	s := &Milestone{request: captureRequest(r), attempt: make(chan struct{}, 1)}
	if len(recovery) == 1 {
		s.recovery = recovery[0]
	}
	return s, nil
}

func (s *Milestone) Inspect(ctx context.Context, observation client.HelperInstallationObservation) (*Readiness, error) {
	if s == nil || s.attempt == nil {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	return InspectInstallation(ctx, s.request, observation, s.recovery)
}

// Execute is called only AFTER actual native admission. Apply/rollback and live
// recovery require the pre-ACK observation, then repeat it before the first
// effect. Offline recovery keeps the original crash-gap reconciliation path.
// Unknown native effects remain fenced. Apply compensates a confirmed swap
// only while its original runtime retains known custody.
func (s *Milestone) Execute(ctx context.Context, native AdmittedRuntime, ready *Readiness, launch client.HelperRelaunchEffects) (*Result, error) {
	if s == nil || s.attempt == nil {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	select {
	case s.attempt <- struct{}{}:
	default:
		return nil, &Failure{Code: "execution_attempt_unknown", Phase: "refused", Uncertain: true}
	}
	if ctx == nil || native == nil {
		return nil, &Failure{Code: "internal", Phase: "refused", Internal: true}
	}
	o := &operation{ctx: ctx, request: s.request, runtime: native, observation: native, phase: "refused"}
	if err := o.check(); err != nil {
		return nil, err
	}
	if s.request.Action != "recover" || s.request.Relaunch {
		if ready == nil || !sameHelperRequest(ready.request, s.request) {
			return nil, o.refuse("readiness_required")
		}
		if err := ready.Recheck(ctx, native); err != nil {
			return nil, err
		}
	}
	if err := o.fence(); err != nil {
		return nil, err
	}
	var result Result
	switch s.request.Action {
	case "apply", "rollback":
		service, err := NewCaptured(ctx, s.request, native)
		if err != nil {
			return nil, err
		}
		if s.request.Action == "apply" {
			applied, err := service.Apply(ctx, ApplyCommand{})
			if err != nil {
				return nil, err
			}
			if applied == nil {
				return nil, &Failure{Code: "internal", Phase: "refused", Internal: true, Uncertain: true}
			}
			result = applied.Result
		} else {
			var bound *Readiness
			if s.request.Predecessor != nil {
				bound = ready
			}
			rolled, err := service.rollback(ctx, bound, native)
			if err != nil {
				return nil, err
			}
			if rolled == nil {
				return nil, &Failure{Code: "internal", Phase: "refused", Internal: true, Uncertain: true}
			}
			result = rolled.Result
		}
	case "recover":
		if s.recovery == nil {
			return nil, &Failure{Code: "recovery_policy_required", Phase: "refused", Internal: true}
		}
		service, err := s.recovery.Bind(ctx, captureRequest(s.request), native)
		if err != nil {
			return nil, err
		}
		if service == nil {
			return nil, &Failure{Code: "recovery_policy_required", Phase: "refused", Internal: true}
		}
		phase, err := service.Reconcile(ctx)
		if err != nil {
			return nil, err
		}
		result.Phase = phase
	}
	// The original native runtime retains incomplete-effect uncertainty on return.
	// Once policy has run, any later failure cannot be a clean preflight refusal.
	o.effected = true
	o.phase = result.Phase
	if s.request.Relaunch && result.Phase == "verified" && result.Code == "" {
		if err := o.completeLaunch(launch); err != nil {
			known, ok := err.(*Failure)
			if !ok || known.Code != "launch_failed" || known.Phase != "launch_requested" || known.Internal || known.Uncertain {
				return nil, err
			}
			result.Code = "launch_failed"
		}
		result.Phase = o.phase
	}
	if s.request.Relaunch && result.Phase == "rolled_back" {
		previous, ok := launch.(client.HelperRollbackRelaunchEffects)
		if !ok {
			return nil, o.refuse("launch_unavailable")
		}
		if err := o.write("rollback_launch_requested"); err != nil {
			return nil, err
		}
		if err := o.call(true, func() error { return previous.LaunchPrevious(o.ctx) }); err != nil {
			return nil, err
		}
		if err := o.write("rollback_completed"); err != nil {
			return nil, err
		}
		result.Phase = o.phase
	}

	if err := o.fence(); err != nil {
		return nil, err
	}
	return &result, nil
}

func (o *operation) completeLaunch(launch client.HelperRelaunchEffects) error {
	if launch == nil {
		return &Failure{Code: "launch_unavailable", Phase: o.phase, Uncertain: true}
	}
	phase := ""
	if err := o.call(false, func() error { var err error; phase, err = o.runtime.ReadPhase(o.ctx); return err }); err != nil {
		return err
	}
	if phase != "verified" {
		return o.refuse("launch_phase")
	}
	if err := o.verify(client.EntryApp, o.request.Target); err != nil {
		return err
	}
	if err := o.fence(); err != nil {
		return err
	}
	if err := o.write("launch_requested"); err != nil {
		return err
	}
	var self release.HelperSelfIdentity
	if err := o.call(false, func() error { var err error; self, err = launch.SelfIdentity(o.ctx); return err }); err != nil {
		return err
	}
	if self.PID <= 1 || self.PID > 2147483647 || self.ProcessStart == "" || len(self.ProcessStart) > 128 {
		return o.refuse("launch_helper_identity")
	}
	if err := o.fence(); err != nil {
		return err
	}
	var nativeErr error
	if err := o.call(true, func() error { nativeErr = launch.LaunchTarget(o.ctx, self); return nativeErr }); err != nil {
		// Only a direct, actual returned nonzero launch with confirmed native
		// cleanup may settle the original launch_failed result. Opaque/late/
		// unknown outcomes retain uncertainty and never take this path.
		if f, ok := nativeErr.(*release.HelperRecoveryFailure); ok && f != nil && f.Code == "launch_failed" && f.Phase == "refused" && !f.Internal && !f.Uncertain && !uncertainCause(f.Cause) && o.ctx.Err() == nil {
			return &Failure{Code: "launch_failed", Phase: o.phase, Cause: nativeErr}
		}
		return err
	}
	return o.write("completed")
}

// Milestones constructs the release updater's Milestones
// (capability.UpdaterMilestones). The readiness it returns is opaque to the updater
// and only its own Milestone reads it back.
type Milestones struct{}

var _ capability.UpdaterMilestones = Milestones{}

func (Milestones) New(ctx context.Context, r release.HelperRequest, recovery ...capability.HelperRecoveryPolicies) (capability.UpdaterMilestone, error) {
	m, err := NewMilestone(ctx, r, recovery...)
	if m == nil {
		return nil, err
	}
	return updaterMilestone{m}, err
}

type updaterMilestone struct{ milestone *Milestone }

func (u updaterMilestone) Inspect(ctx context.Context, observation client.HelperInstallationObservation) (capability.UpdaterReadiness, error) {
	ready, err := u.milestone.Inspect(ctx, observation)
	if ready == nil {
		return nil, err
	}
	return ready, err
}

// Execute hands native to Milestone.Execute as both the admitted runtime and
// its launch port, exactly as the composition always did.
func (u updaterMilestone) Execute(ctx context.Context, native client.UpdaterRuntime, ready capability.UpdaterReadiness) (*capability.UpdaterResult, error) {
	readiness, _ := ready.(*Readiness)
	result, err := u.milestone.Execute(ctx, native, readiness, native)
	if result == nil {
		return nil, err
	}
	return &capability.UpdaterResult{Phase: result.Phase, Code: result.Code}, err
}
