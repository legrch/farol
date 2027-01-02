// Package connector owns one trusted external Computer connector lifetime.
// It stores only volatile liveness and an immutable ceiling; access Store remains
// the sole authority journal. It owns no Task, Chat, browser or provider lifecycle.
package connector

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type phase uint8

const (
	pending phase = iota
	publishing
	active
	unavailable
	withdrawn
)

type Capability struct {
	// gate serializes one connector owner. Trusted root supplies a distinct one with
	// synchronous, no-IO Lock/Unlock; never share it with Store or guard.
	gate                 gate.Gate
	journal              capabilityport.ConnectorJournal
	guard                capabilityport.CurrentConnectorGuard
	launch               capabilityport.ConnectorLaunch
	ceiling              connector.ExecutionCeiling
	binding              authority.Binding
	phase                phase
	clock                clock.Clock
	publicationConfirmed bool
	withdrawalConfirmed  bool
	ownerStopConfirmed   bool
}

var (
	_ capabilityport.ConnectorParticipant = (*Capability)(nil)
	_ peerport.CurrentTaskAdmission       = (*Capability)(nil)
	_ clientport.ConnectorObserver[*int]  = Session[*int]{}
)

// New is for trusted root, never a wire handler. It performs no persistence and
// starts pending even when the journal already contains this participant. Root
// must supply freshly minted lifetime correlations and a qualified host guard.
func New(ownerGate gate.Gate, journal capabilityport.ConnectorJournal, guard capabilityport.CurrentConnectorGuard, now clock.Clock, launch capabilityport.ConnectorLaunch) (*Capability, error) {
	h := launch.Host
	i := launch.Admission
	if ownerGate == nil || journal == nil || guard == nil || now == nil || !h.Client.Valid() || h.ProfileID == "" || h.BackendGeneration == "" || h.BuildID == "" || h.RuntimeID == "" || h.LaunchDigest == "" || h.ConnectorGeneration == 0 || i.OwnerID == "" || i.SessionID == "" || i.TaskID == "" || i.TaskEpoch == 0 || i.AuthorityID == "" || launch.Participant.ParticipantID == "" || launch.TurnCorrelation == "" {
		return nil, failure()
	}
	launch = cloneLaunch(launch)
	g, err := authority.Derive(launch.Approval, launch.Admission, now.Now())
	if err != nil {
		return nil, err
	}
	p, err := authority.Create(*g, launch.Participant)
	if err != nil {
		return nil, err
	}
	c := &Capability{
		gate:    ownerGate,
		journal: journal,
		guard:   guard,
		launch:  launch,
		clock:   now,
		ceiling: connector.ExecutionCeiling{
			Participant: p.Clone(),
			Approval:    launch.Approval.Clone(),
		},
		binding: authority.Binding{
			Identity:      i.Identity,
			ParticipantID: p.ParticipantID,
			TurnID:        launch.TurnCorrelation,
		},
	}
	return c, nil
}

func cloneLaunch(v capabilityport.ConnectorLaunch) capabilityport.ConnectorLaunch {
	v.Approval = v.Approval.Clone()
	v.Admission.Policy = (authority.Grant{Policy: v.Admission.Policy}).Clone().Policy
	return v
}
func failure() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
}
func classify(err error) error {
	var f *domain.AuthorityFailure
	if errors.As(err, &f) {
		return err
	}
	return failure()
}

func healthCopyMillis(value *uint64) *uint64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// guarded runs under the owner gate. Host loss/settings fences are terminal for
// this owner; a later positive guard value cannot reactivate it. Consumer errors
// (for example capability denial) do not revoke an otherwise current connector.
func (c *Capability) guarded(ctx context.Context, inspect func() error) error {
	calls := 0
	var callbackErr error
	valid := false
	err := c.guard.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
		Host: c.launch.Host,
		Inspect: func(current bool) error {
			calls++
			if calls != 1 || !current {
				callbackErr = failure()
				return callbackErr
			}
			valid = true
			callbackErr = inspect()
			return callbackErr
		},
	})
	if calls != 1 || !valid || err != nil && (callbackErr == nil || !errors.Is(err, callbackErr)) {
		c.phase = unavailable
		return failure()
	}
	return callbackErr
}

// withCurrent provides an independent value under the synchronous owner gate.
// Pending/publishing is absent; unsettled/withdrawn is unavailable. No journal,
// filesystem, native host or provider call is made on entry. Only one workspace-parent
// mkdir or final file publication callback may run native IO under these locks.
// Trusted root approval renewal may also publish one prepared Store snapshot;
// staging, durability and readback stay outside, with no owner/Store reentry.
func (c *Capability) withCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if c == nil || inspect == nil {
		return failure()
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if c.phase == unavailable || c.phase == withdrawn {
		return failure()
	}
	// The guard reads a done request as lost host authority, which is terminal
	// for this owner. A caller that gave up while the guard waited for its gates
	// revokes nothing, so its cancellation is judged here, once the host is known
	// to be current.
	return c.guarded(context.WithoutCancel(ctx), func() error {
		if ctx.Err() != nil {
			return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
		}
		if c.phase != active {
			return inspect(nil)
		}
		value := c.binding
		return inspect(&value)
	})
}

// Session is the participant owner of the slot whose attachment is A, as the
// connector session observes and verifies it.
type Session[A comparable] struct {
	// Owner is the owner of an attachment that is not the zero one, nil while it
	// holds none.
	Owner func(A) *Capability
	// Unavailable refuses a slot without an owner.
	Unavailable func() error
}

var _ clientport.ConnectorObserver[*int] = Session[*int]{}

func (s Session[A]) owner(attachment A) *Capability {
	var none A
	if attachment == none {
		return nil
	}
	return s.Owner(attachment)
}
