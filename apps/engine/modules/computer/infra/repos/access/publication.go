package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Held is the access Store a root holds. WithOwnerApproval is its protected read
// of the owner approval, UpdateApprovalWithPublication its renewal publication
// and TransitionEffectSnapshot the exact-original-intent read of a continuity
// withdrawal.
type Held interface {
	repo.AccessRepository
	Status(context.Context) (Status, error)
	UpdateApproval(context.Context, uint64, authority.Approval) error
	Admit(context.Context, uint64, authority.Admission, authority.ParticipantAdmission) (*authority.Participant, error)
	WithOwnerApproval(context.Context, func(Status, *authority.Approval) error) error
	UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error
	TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (Status, error)
}

var (
	_ Held                  = (*Store)(nil)
	_ repo.PublicationStore = Publication{}
	_ repo.IntentStore      = Publication{}
)

// Publication is the held access Store as the publication service uses it.
// Each call asks held, so it follows the Store the composition holds now.
type Publication struct{ held func() Held }

// NewPublication adapts the Store held returns.
func NewPublication(held func() Held) Publication { return Publication{held: held} }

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
	return p.held().WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error { return inspect(approvalStatus(status), a) })
}

// UpdateApprovalWithPublication publishes a renewal, running publish under the
// Store gate.
func (p Publication) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, publish func(func() error) error) error {
	return p.held().UpdateApprovalWithPublication(ctx, revision, a, publish)
}

// TransitionEffectSnapshot is the exact-original-intent read of a continuity
// withdrawal. Ordinary Deactivate is unusable with a pending WAL: its
// Store.Status refuses.
func (p Publication) TransitionEffectSnapshot(ctx context.Context, original string, phase journal.Phase, planned journal.Receipt) (repo.ApprovalStatus, error) {
	status, err := p.held().TransitionEffectSnapshot(ctx, original, phase, planned)
	return approvalStatus(status), err
}

// OutcomeUnknown reports a Store error whose effect may have happened.
func (p Publication) OutcomeUnknown(err error) bool { return OutcomeUnknown(err) }
