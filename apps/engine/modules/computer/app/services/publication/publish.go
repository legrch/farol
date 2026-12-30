package publication

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Publisher binds the preparation of one approval to its root. Prepare
// runs under the effects gate, after retirement and context checks and
// before reading the fence. Its error is returned unchanged.
type Publisher struct {
	Root    *Service
	Prepare func(context.Context) (*Prepared, error)
}

// PublishCommand names the operation that may claim this publication once.
type PublishCommand struct {
	OperationID string
}

// PublishResult is the acknowledged receipt identity.
type PublishResult struct {
	Publication wire.Publication
}

// Publish writes one approval to the Store and installs its record at the
// fence revision it started from. Every refusal before the claim leaves the
// Store, the claim set and the record untouched: a retiring root, an ended
// context, a Prepare refusal, an unparsable fence or revision, a fence that
// is not withdrawn at that revision, and a republication of the current
// fence. After the claim, a Store refusal returns as is and poisons the root
// only when its outcome is unknown; an unconfirmed Store state or a receipt
// digest failure poisons it. A known effect that crossed a withdrawal leaves
// the root unknown and installs nothing.
func (p Publisher) Publish(ctx context.Context, cmd PublishCommand) (*PublishResult, error) {
	s := p.Root
	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring || ctx == nil || ctx.Err() != nil || p.Prepare == nil {
		return nil, s.unavailable()
	}
	in, err := p.Prepare(ctx)
	if err != nil {
		return nil, err
	}
	if in == nil {
		return nil, s.unavailable()
	}
	fence, err := strconv.ParseUint(in.Fence, 10, 64)
	if err != nil {
		return nil, err
	}
	revision, err := strconv.ParseUint(in.ExpectedRevision, 10, 64)
	if err != nil {
		return nil, err
	}
	if out, _ := s.Inactive(ctx, InactiveQuery{Fence: fence}); !out.Inactive {
		return nil, s.unavailable()
	}
	s.state.Lock()
	republished := s.known != nil && s.known.Publication.Fence == in.Fence
	s.state.Unlock()
	if republished {
		return nil, s.unavailable()
	}
	// Preparation can wait on other owners: an ended context spends no claim.
	if ctx.Err() != nil {
		return nil, s.unavailable()
	}
	if err := s.claims.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	approval := in.Approval
	if err := s.store.UpdateApproval(ctx, revision, approval); err != nil {
		if s.store.OutcomeUnknown(err) {
			s.poison()
		}
		return nil, err
	}
	status, err := s.store.Status(ctx)
	if err != nil || revision == math.MaxUint64 || status.Revision != revision+1 || status.Generation != approval.Generation || !status.ApprovalPresent || ctx.Err() != nil {
		s.poison()
		return nil, s.publicationUnknown()
	}
	digest, err := s.codec.ApprovalDigest(approval)
	if err != nil {
		s.poison()
		return nil, err
	}
	identity := wire.Publication{Fence: in.Fence, StoreRevision: strconv.FormatUint(status.Revision, 10), SettingsRevision: in.SettingsRevision,
		Generation: strconv.FormatUint(approval.Generation, 10), ApprovalDigest: digest, PublishOperationID: cmd.OperationID}
	known := &Known{Publication: identity, Approval: approval.Clone(), Task: in.Task, Renewable: in.Renewable}
	commit := committing{root: s, install: func() { s.known = known; s.published(fence) }}
	if _, err := commit.Commit(ctx, CommitCommand{Fence: fence}); err != nil {
		return nil, s.publicationUnknown()
	}
	return &PublishResult{Publication: identity}, nil
}

var errPublicationUnknown = errors.New("COMPUTER_PUBLICATION_UNKNOWN")

// PublicationUnknown is the outcome of a publication whose Store effect may
// have happened, as composition gives it to the Service.
func PublicationUnknown() error { return errPublicationUnknown }

// Prepared is one validated publication request: the parsed approval, the
// opaque Task selection derived for it, the exact decimal fence and expected
// Store revision as requested, the Settings revision and the standing
// renewal consent.
type Prepared struct {
	Approval                authority.Approval
	Task                    any
	Fence, ExpectedRevision string
	SettingsRevision        string
	Renewable               bool
}
