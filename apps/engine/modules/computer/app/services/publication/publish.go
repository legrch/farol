package publication

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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

// PublishCommand publishes one approval under one operation ID. Prepare
// validates and parses the request; it runs under the effects gate, after
// the retirement and context checks and before the fence is read, and its
// error is returned unchanged.
type PublishCommand struct {
	OperationID string
	Prepare     func(context.Context) (*Prepared, error)
}

// PublishResult is the acknowledged receipt identity.
type PublishResult struct {
	Publication connector.Publication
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
func (s *Service) Publish(ctx context.Context, cmd PublishCommand) (*PublishResult, error) {
	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring || ctx == nil || ctx.Err() != nil || cmd.Prepare == nil {
		return nil, s.unavailable()
	}
	in, err := cmd.Prepare(ctx)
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
	identity := connector.Publication{Fence: in.Fence, StoreRevision: strconv.FormatUint(status.Revision, 10), SettingsRevision: in.SettingsRevision,
		Generation: strconv.FormatUint(approval.Generation, 10), ApprovalDigest: digest, PublishOperationID: cmd.OperationID}
	known := &Known{Publication: identity, Approval: approval.Clone(), Task: in.Task, Renewable: in.Renewable}
	if _, err := s.Commit(ctx, CommitCommand{Fence: fence, Install: func() { s.known = known; s.published(fence) }}); err != nil {
		return nil, s.publicationUnknown()
	}
	return &PublishResult{Publication: identity}, nil
}

// AmendCommand derives again what one publication carries for another owner,
// from the approval it was published with.
type AmendCommand struct {
	Publication connector.Publication
	Select      func(context.Context, authority.Approval) (any, error)
}

// AmendResult says whether the publication carries the new selection.
type AmendResult struct{ Amended bool }

// Amend replaces, in place, what the named publication carries for another
// owner. The fence, the approval and the receipt stay, so whoever is bound to the
// publication stays bound. A publication that was withdrawn or replaced is left
// alone. Select runs outside every gate.
func (s *Service) Amend(ctx context.Context, cmd AmendCommand) (*AmendResult, error) {
	if ctx == nil || ctx.Err() != nil || cmd.Select == nil {
		return nil, s.unavailable()
	}
	s.state.Lock()
	held := s.knownCopy()
	s.state.Unlock()
	if held == nil || held.Publication != cmd.Publication {
		return &AmendResult{}, nil
	}
	fence, err := strconv.ParseUint(held.Publication.Fence, 10, 64)
	if err != nil {
		return nil, err
	}
	selected, err := cmd.Select(ctx, held.Approval)
	if err != nil {
		return nil, err
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown || s.exhausted || s.withdrawing || s.revision != fence || s.known == nil || s.known.Publication != cmd.Publication {
		return &AmendResult{}, nil
	}
	s.known.Task = selected
	return &AmendResult{Amended: true}, nil
}
