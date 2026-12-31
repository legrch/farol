package consent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainaccount "github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Capture correlates the resolved selection with the account model policy under
// the account gate, so the approval it keeps is the current one. A failure
// returns a nil interface.
func (c *Capability) Capture(ctx context.Context, cmd capability.CaptureModelCommand) (capability.CapturedModel, error) {
	principal := cmd.Account
	if ctx == nil || c == nil || c.models == nil || principal == nil || principal.Grant == nil || cmd.Clock == nil {
		return nil, errCaptureInvalid
	}
	model := &capturedModel{owner: c, clock: cmd.Clock, capture: cmd.Capture, observation: cmd.Observation}
	err := principal.Grant.WithCurrent(ctx, cmd.Scope, principal.ApprovalID, cmd.Observation, func(granted domainaccount.Approval) error {
		var err error
		model.approval = granted
		model.original, err = c.models.Correlate(cmd.Capture, granted, cmd.Observation, cmd.Clock.NowMillis())
		return err
	})
	if err != nil {
		return nil, err
	}
	if model.original == nil {
		return nil, errCaptureInvalid
	}
	return model, nil
}

var (
	errCaptureInvalid  = errors.New("chat_model_capture_invalid")
	errApprovalCrossed = errors.New("chat_model_approval_crossed")
	errModelCrossed    = errors.New("chat_model_selection_crossed")
)

// capturedModel is the Browser route's detached policy capture, not a catalogue
// discovery result or SIWC entitlement. The private account grant remains the
// authority; no model value can reconstruct it.
type capturedModel struct {
	owner       *Capability
	clock       client.AccountClock
	capture     domainselection.Capture
	approval    domainaccount.Approval
	observation approval.AccountObservation
	original    client.BrowserModel
}

// Approval and Observation are the facts the capture was made against.
func (m *capturedModel) Approval() domainaccount.Approval { return m.approval }

func (m *capturedModel) Observation() approval.AccountObservation { return m.observation }

// Original is the mapping captured at admission.
func (m *capturedModel) Original() client.BrowserModel { return m.original }

// Dispatch runs under the SAME account gate. It mints only a per-turn detached
// model correlation value from fresh verification facts; it cannot change the
// account, model, configuration epoch or capability evidence chosen at
// admission. The returned check is the final one, inside the Chat guard.
func (m *capturedModel) Dispatch(granted domainaccount.Approval, observation approval.AccountObservation) (func() error, error) {
	if m == nil || m.clock == nil || granted != m.approval {
		return nil, errApprovalCrossed
	}
	dispatch, err := m.owner.models.Correlate(m.capture, granted, observation, m.clock.NowMillis())
	if err != nil || dispatch == nil || dispatch.Resolved().Pin() != m.original.Resolved().Pin() || dispatch.Resolved().Capabilities() != m.original.Resolved().Capabilities() {
		return nil, errModelCrossed
	}
	// No IO or owner reentry. The final check runs account -> exact Chat guard,
	// so gate wait consumes this original observation's freshness interval.
	return func() error {
		return dispatch.Recheck(m.clock.NowMillis())
	}, nil
}
