package preservation

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	domainjournal "github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// DiscoverQuery selects one discovery: its scope generation and digests are
// empty, and the discovery supplies them.
type DiscoverQuery struct {
	Input store.PreservedRecoveryInput
	Visit func(store.PreservedRecoveryInspection) error
}

// DiscoverResult reports a completed discovery; it went to Visit.
type DiscoverResult struct{}

// Discover discovers only a candidate canonical scope, then observes it. The
// observation retains all original claims, namespace checks and exact digest
// selection; neither read supplies recovery, process, retirement or replay
// authority.
func (s *Service) Discover(ctx context.Context, q DiscoverQuery) (*DiscoverResult, error) {
	if err := s.discover(ctx, q.Input, q.Visit); err != nil {
		return nil, err
	}
	return &DiscoverResult{}, nil
}

func (s *Service) discover(ctx context.Context, in store.PreservedRecoveryInput, visit func(store.PreservedRecoveryInspection) error) error {
	if visit == nil || !s.discoverable(in) {
		return archive.Refused
	}
	ctx, err := Bind(ctx, s.deps.Now)
	if err != nil {
		return err
	}
	// Capture the complete caller selection before any native observation.
	in.Mutations = append([]recovery.ComputerOwnerRecord(nil), in.Mutations...)
	scope, err := s.scope(ctx, in)
	if err != nil || ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	in.Selection.Current.Scope = scope
	return s.observe(ctx, in, visit)
}

func (s *Service) discoverable(in store.PreservedRecoveryInput) bool {
	v := s.deps.ValidID
	c := in.Selection
	return s.deps.Profiles.Valid(in.Profile) && recovery.DevRoot(in.Profile.Root) && v(in.OwnerID) && v(in.ComputerID) &&
		c.BuildID == s.deps.BuildID && v(c.OperationID) && v(c.HostLifetimeID) && v(c.ChildLaunchID) &&
		c.Current.Scope.ProfileID == in.Profile.ProfileID && c.Current.Scope.BackendGeneration == "" &&
		c.Next.ProfileID == in.Profile.ProfileID && v(c.Next.BackendGeneration) &&
		c.HandoffDigest == ([32]byte{}) && c.LifecycleDigest == ([32]byte{}) && c.ResultsDigest == ([32]byte{}) &&
		in.AccessDigest != ([32]byte{}) && len(in.Mutations) <= recovery.PreservedMutations
}

// Qualify and close this diagnostic owner before reacquiring the complete
// canonical observation. Only the existing lifecycle decoder derives the
// generation. An unknown close, changed root or expired original budget
// publishes no scope.
func (s *Service) scope(ctx context.Context, in store.PreservedRecoveryInput) (scope domainjournal.Scope, result error) {
	qualified, err := s.deps.Profiles.Qualify(in.Profile)
	if err != nil {
		return scope, err
	}
	defer func() {
		result = errors.Join(result, qualified.Close())
		if ctx.Err() != nil {
			result = errors.Join(result, archive.Refused)
		}
	}()
	computer, chat, err := qualified.Roots()
	if err != nil {
		return scope, err
	}
	parent := domainjournal.Root{Device: in.Profile.Device, Inode: in.Profile.Inode, OwnerUID: chat.OwnerUID}
	identity := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	if in.Selection.Current.ParentRoot != parent || in.Selection.Current.ChatRoot != identity {
		return scope, archive.Refused
	}
	observed, err := s.deps.Journals.Inspect(ctx, chat)
	if err != nil {
		return scope, err
	}
	if observed == nil || observed.Scope.ProfileID != in.Profile.ProfileID || !s.deps.ValidID(observed.Scope.BackendGeneration) || observed.Root != identity {
		return scope, archive.Refused
	}
	currentComputer, currentChat, err := qualified.Roots()
	if err != nil || currentComputer != computer || currentChat != chat || ctx.Err() != nil {
		return scope, errors.Join(err, archive.Refused)
	}
	return observed.Scope, nil
}
