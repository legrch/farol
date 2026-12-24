package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Held is what every held access Store has. The owner approval read, the
// renewal publication and the transition snapshot are optional to it: the
// concrete Store has all three, and Publication refuses the one a Store lacks.
type Held interface {
	repo.AccessRepository
	Status(context.Context) (Status, error)
	UpdateApproval(context.Context, uint64, authority.Approval) error
	Admit(context.Context, uint64, authority.Admission, authority.ParticipantAdmission) (*authority.Participant, error)
}

// OwnerApprovals is the Store's protected read of the owner approval.
type OwnerApprovals interface {
	WithOwnerApproval(context.Context, func(Status, *authority.Approval) error) error
}

type renewals interface {
	UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error
}

type transitions interface {
	TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (Status, error)
}

var (
	_ Held                  = (*Store)(nil)
	_ OwnerApprovals        = (*Store)(nil)
	_ renewals              = (*Store)(nil)
	_ transitions           = (*Store)(nil)
	_ repo.PublicationStore = Publication{}
	_ repo.IntentStore      = Publication{}
	_ repo.RelayStore       = Publication{}
)

// gate is one lock of a root that its owners share.
type gate interface {
	Lock()
	TryLock() bool
	Unlock()
}

// Root is one Computer root as its owners share it: its four locks, what it
// holds at the moment they ask, and the claim of one operation ID.
type Root struct {
	Effects, Fence, State gate
	Projection            interface {
		gate
		RLock()
		RUnlock()
	}
	Store    func() Held
	Native   func() store.Workspace
	Clock    func() port.Clock
	Identity func() repo.PublicationIdentity
	Claim    func(operation string) error
}

// Publication is the held access Store as the publication service uses it.
// Each call asks held, so it follows the Store the composition holds now.
type Publication struct {
	held        func() Held
	unavailable func() error
}

// NewPublication adapts the Store held returns. unavailable builds the refusal
// of an optional read or write that Store lacks.
func NewPublication(held func() Held, unavailable func() error) Publication {
	return Publication{held: held, unavailable: unavailable}
}

func approvalStatus(status Status) repo.ApprovalStatus {
	return repo.ApprovalStatus{Revision: status.Revision, Generation: status.Generation, ApprovalPresent: status.ApprovalPresent}
}

// WithSnapshot reads one participant's access snapshot.
func (p Publication) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return p.held().WithSnapshot(ctx, participantID, inspect)
}

// Admit records one participant admission at revision.
func (p Publication) Admit(ctx context.Context, revision uint64, admission authority.Admission, participant authority.ParticipantAdmission) (*authority.Participant, error) {
	return p.held().Admit(ctx, revision, admission, participant)
}

// Status is the protected approval state.
func (p Publication) Status(ctx context.Context) (repo.ApprovalStatus, error) {
	status, err := p.held().Status(ctx)
	return approvalStatus(status), err
}

// UpdateApproval publishes an approval at revision.
func (p Publication) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	return p.held().UpdateApproval(ctx, revision, a)
}

// WithOwnerApproval inspects the owner approval under the Store gate.
func (p Publication) WithOwnerApproval(ctx context.Context, inspect func(repo.ApprovalStatus, *authority.Approval) error) error {
	store, ok := p.held().(OwnerApprovals)
	if !ok {
		return p.unavailable()
	}
	return store.WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error { return inspect(approvalStatus(status), a) })
}

// Renewable reports whether the Store can publish an approval renewal.
func (p Publication) Renewable() bool {
	_, ok := p.held().(renewals)
	return ok
}

// UpdateApprovalWithPublication publishes a renewal, running publish under the
// Store gate.
func (p Publication) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, publish func(func() error) error) error {
	store, ok := p.held().(renewals)
	if !ok {
		return p.unavailable()
	}
	return store.UpdateApprovalWithPublication(ctx, revision, a, publish)
}

// TransitionEffectSnapshot is the exact-original-intent read of a continuity
// withdrawal. Ordinary Deactivate is unusable with a pending WAL: its
// Store.Status refuses.
func (p Publication) TransitionEffectSnapshot(ctx context.Context, original string, phase journal.Phase, planned journal.Receipt) (repo.ApprovalStatus, error) {
	store, ok := p.held().(transitions)
	if !ok {
		return repo.ApprovalStatus{}, p.unavailable()
	}
	status, err := store.TransitionEffectSnapshot(ctx, original, phase, planned)
	return approvalStatus(status), err
}

// OutcomeUnknown reports a Store error whose effect may have happened.
func (p Publication) OutcomeUnknown(err error) bool { return OutcomeUnknown(err) }
