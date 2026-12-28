package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Session is the participant owner of the slot whose attachment is A, as the
// connector session observes and verifies it.
type Session[A comparable] struct {
	// Owner is the owner of an attachment that is not the zero one, nil while it
	// holds none.
	Owner func(A) *Service
	// Unavailable refuses a slot without an owner.
	Unavailable func() error
}

var _ client.ConnectorObserver[*int] = Session[*int]{}

func (s Session[A]) owner(attachment A) *Service {
	var none A
	if attachment == none {
		return nil
	}
	return s.Owner(attachment)
}

// healthOf is the owner's health observation as the session service's
// detached value.
func healthOf(observed *ObserveHealthResult) *client.ConnectorHealth {
	return &client.ConnectorHealth{State: observed.State, Reason: observed.Reason, LocalReady: observed.LocalReady,
		ObservedAtMillis: observed.ObservedAtMillis, ValidUntilMillis: observed.ValidUntilMillis,
		LastPollSuccessMillis: observed.LastPollSuccessMillis, LastResponseAcceptedMillis: observed.LastResponseAcceptedMillis,
		NextRetryMillis: observed.NextRetryMillis}
}

// ObserveHealth is the owner's health observation of one slot.
func (s Session[A]) ObserveHealth(ctx context.Context, attachment A, query client.ConnectorHealthQuery) (*client.ConnectorHealth, error) {
	observed, err := s.owner(attachment).ObserveHealth(ctx, ObserveHealthQuery{ExpectedInstanceID: query.ExpectedInstanceID, Snapshot: query.Snapshot})
	if err != nil {
		return nil, err
	}
	return healthOf(observed), nil
}

// ObserveOwnerStoppedHealth is the retired owner's negative observation of a
// closed slot. A closed origin whose attachment holds no owner is refused
// here, after the session's first recovery read; it cannot occur in
// production, because only a Close that confirmed the owner's stop retires an
// origin.
func (s Session[A]) ObserveOwnerStoppedHealth(ctx context.Context, attachment A, expectedInstanceID string) (*client.ConnectorHealth, error) {
	owner := s.owner(attachment)
	if owner == nil {
		return nil, s.Unavailable()
	}
	observed, err := owner.ObserveOwnerStoppedHealth(ctx, ObserveOwnerStoppedHealthQuery{ExpectedInstanceID: expectedInstanceID})
	if err != nil {
		return nil, err
	}
	return healthOf((*ObserveHealthResult)(observed)), nil
}

// ObservePolling is the owner's polling observation of one slot.
func (s Session[A]) ObservePolling(ctx context.Context, attachment A, query client.ConnectorPollingQuery) (*client.ConnectorPolling, error) {
	observed, err := s.owner(attachment).ObservePolling(ctx, ObservePollingQuery{Cycles: query.Cycles, Errors: query.Errors, LastSuccessMillis: query.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &client.ConnectorPolling{State: string(observed.State), ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}

// VerificationOwner is the slot's owner as the verification uses it, nil
// without one.
func (s Session[A]) VerificationOwner(attachment A) capability.VerificationOwner {
	owner := s.owner(attachment)
	if owner == nil {
		return nil
	}
	return Borrow(owner)
}

// Lent is the owner of one slot as another module's operations on it ask for
// its current publication. A nil Owner has none.
type Lent struct {
	Owner       *Service
	Unavailable func() error
}

// WithPublication runs inspect under the slot owner's current-publication gate;
// bound reports a slot with a task binding. inspect copies values only.
func (l Lent) WithPublication(ctx context.Context, inspect func(bound bool) error) error {
	return Borrow(l.Owner).WithCurrent(ctx, func(binding *authority.Binding) error { return inspect(binding != nil) })
}

// Published refuses a slot whose owner has no task binding now.
func (l Lent) Published(ctx context.Context) error {
	return l.WithPublication(ctx, func(bound bool) error {
		if !bound {
			return l.Unavailable()
		}
		return nil
	})
}
