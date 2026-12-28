package execution

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Route belongs to trusted root composition. It captures the selected live
// Task/Chat owner and native Computer owner; wire IDs select neither. It owns
// no positive admission cache and never opens, restores or repairs state.
type Route struct {
	Issuer *Service
	// Sealed is the issuer's own approval ceiling, kept only to explain a
	// refusal it already made; it never admits, renews or widens anything.
	Sealed    authority.Approval
	Workspace store.Workspace
	Clock     port.Clock
	// BeforeAdmission is the join only trusted composition selects. A fixed
	// lease never calls it again at disclosure, cancellation or publication.
	BeforeAdmission func(context.Context) error
}

// NewRoute builds a route over existing consumer ports.
func NewRoute(access repo.AccessRepository, current peer.CurrentTaskAdmission, seal Ceiling, native store.Workspace, clock port.Clock) (*Route, error) {
	if native == nil {
		return nil, unavailable()
	}
	issuer, err := New(access, current, clock, seal)
	if err != nil {
		return nil, err
	}
	return &Route{Issuer: issuer, Sealed: seal.Approval.Clone(), Workspace: native, Clock: clock}, nil
}

// RouteRefusal is a route's refusal in the words of an operation on it. No
// unclassified error establishes an absent owner or replay.
func RouteRefusal(err error) error {
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure == nil {
		return err
	}
	if failure.Source == "approval-refresh" {
		return authority.Fail(failure.Code, "authority-store")
	}
	// Connector lifetime withdrawal is an unavailable current authority.
	if failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "connector-owner" {
		return unavailable()
	}
	return authority.Fail(failure.Code, failure.Source)
}

// Over is a copy of the route as it is now with another workspace.
func (r *Route) Over(native store.Workspace) *Route {
	selected := *r
	selected.Workspace = native
	return &selected
}

// Select takes the one lease of an ordinary operation that expects a binding.
func (r *Route) Select(ctx context.Context, expected authority.Binding, kind authority.Capability) (*Lease, error) {
	if r == nil || r.Issuer == nil {
		return nil, unavailable()
	}
	// Exactly one immutable ordinary read lease for this entire parsed operation.
	// Computer's snapshot gate encloses the existing Task/Chat no-IO owner gate.
	lease, err := r.Admit(ctx, kind)
	return expect(lease, err, expected)
}

// SelectCatalogue takes the one lease of a catalogue that expects a binding.
func (r *Route) SelectCatalogue(ctx context.Context, expected authority.Binding) (*Lease, error) {
	if r == nil || r.Issuer == nil {
		return nil, unavailable()
	}
	lease, err := r.AdmitCatalogue(ctx)
	return expect(lease, err, expected)
}

func expect(lease *Lease, err error, expected authority.Binding) (*Lease, error) {
	if err != nil {
		return nil, RouteRefusal(err)
	}
	if lease.Binding() != expected {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return lease, nil
}

// Admit joins the pre-admission step and admits one lease of kind.
func (r *Route) Admit(ctx context.Context, kind authority.Capability) (*Lease, error) {
	if err := r.join(ctx); err != nil {
		return nil, err
	}
	admitted, err := r.Issuer.Admit(ctx, AdmitQuery{Kind: kind})
	if err != nil {
		return nil, err
	}
	return admitted.Lease, nil
}

// AdmitCatalogue joins the pre-admission step and admits one catalogue lease.
func (r *Route) AdmitCatalogue(ctx context.Context) (*Lease, error) {
	if err := r.join(ctx); err != nil {
		return nil, err
	}
	admitted, err := r.Issuer.AdmitCatalogue(ctx, AdmitCatalogueQuery{})
	if err != nil {
		return nil, err
	}
	return admitted.Lease, nil
}

func (r *Route) join(ctx context.Context) error {
	if r.BeforeAdmission == nil {
		return nil
	}
	return r.BeforeAdmission(ctx)
}

// Lend admits one lease of kind for one operation of another module: its
// deadline, and a check that it still holds.
func (r *Route) Lend(ctx context.Context, kind authority.Capability) (time.Time, func(context.Context) error, error) {
	lease, err := r.Admit(ctx, kind)
	if err != nil {
		return time.Time{}, nil, err
	}
	return lease.Deadline(), func(ctx context.Context) error {
		return lease.WithSnapshot(ctx, lease.Binding().ParticipantID, func(port.AccessSnapshot) error { return nil })
	}, nil
}

// LendRead is Lend for a read.
func (r *Route) LendRead(ctx context.Context) (time.Time, func(context.Context) error, error) {
	return r.Lend(ctx, authority.Read)
}

// Session is the route of the slot whose attachment is A, as the connector
// session admits a verification on it.
type Session[A any] struct{ Route func(A) *Route }

// AdmitVerification admits the one lease of a verification on the slot's route.
func (s Session[A]) AdmitVerification(ctx context.Context, attachment A, catalogue bool) (capability.VerificationLease, error) {
	route := s.Route(attachment)
	admit := func(ctx context.Context) (*Lease, error) { return route.Admit(ctx, authority.List) }
	if catalogue {
		admit = route.AdmitCatalogue
	}
	lease, err := admit(ctx)
	if err != nil {
		return nil, err
	}
	return lease, nil
}
