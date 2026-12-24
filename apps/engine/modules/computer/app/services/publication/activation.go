package publication

import (
	"context"
	"errors"
	"math"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ErrCrossed reports a Commit whose fence moved, was activated or was
// exhausted after the caller's known effect. The root is unknown from then
// on; the caller maps it to its own unknown outcome.
var ErrCrossed = errors.New("publication: fence crossed")

// withdraw deactivates the fence and advances it. The last revision
// exhausts it.
func (s *Service) withdraw() (uint64, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	s.active = false
	if s.exhausted || s.revision == math.MaxUint64 {
		s.exhausted = true
		return 0, s.unavailable()
	}
	s.revision++
	return s.revision, nil
}

// current reports, with the fence gate held, whether fence is the active
// unexhausted revision and no withdrawal is under way.
func (s *Service) current(fence uint64) bool {
	return s.active && !s.exhausted && !s.withdrawing && s.revision == fence
}

// bar makes every reader refuse at once, while the fence stays where an
// admission under way started from.
func (s *Service) bar() {
	s.fence.Lock()
	defer s.fence.Unlock()
	s.withdrawing, s.withdrawingAt = true, s.revision
}

// published ends the bar for a publication that started after it. The caller
// holds the fence gate.
func (s *Service) published(fence uint64) {
	if fence > s.withdrawingAt {
		s.withdrawing = false
	}
}

// WithdrawingQuery asks whether a withdrawal is under way.
type WithdrawingQuery struct{}

// WithdrawingResult answers WithdrawingQuery.
type WithdrawingResult struct {
	Withdrawing bool
}

// Withdrawing reports whether a withdrawal stands: no admission may claim then.
// Inactive does not report it, so that an admission which has claimed settles.
func (s *Service) Withdrawing(_ context.Context, _ WithdrawingQuery) (*WithdrawingResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &WithdrawingResult{Withdrawing: s.withdrawing}, nil
}

// InactiveQuery asks whether one fence revision is withdrawn and current.
type InactiveQuery struct {
	Fence uint64
}

// InactiveResult answers InactiveQuery.
type InactiveResult struct {
	Inactive bool
}

// Inactive reports whether fence is the exact current nonzero revision of
// an unexhausted, withdrawn fence: the only state a publication or an
// admission may start from.
func (s *Service) Inactive(_ context.Context, q InactiveQuery) (*InactiveResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &InactiveResult{Inactive: !s.active && !s.exhausted && q.Fence != 0 && s.revision == q.Fence}, nil
}

// ActiveQuery asks whether one fence revision is active.
type ActiveQuery struct {
	Fence uint64
}

// ActiveResult answers ActiveQuery.
type ActiveResult struct {
	Active bool
}

// Active reports whether fence is the active revision of an unexhausted
// fence.
func (s *Service) Active(_ context.Context, q ActiveQuery) (*ActiveResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &ActiveResult{Active: s.current(q.Fence)}, nil
}

// ActivateCommand activates one exact withdrawn revision.
type ActivateCommand struct {
	Fence uint64
}

// ActivateResult reports the activation.
type ActivateResult struct{}

// Activate activates fence when it is the current nonzero revision of a
// withdrawn, unexhausted fence. Any other state refuses and changes nothing.
// While a withdrawal is under way it activates nothing and reports no failure:
// the admission that asks has settled, and no reader is served by it.
func (s *Service) Activate(_ context.Context, cmd ActivateCommand) (*ActivateResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	if s.active || s.exhausted || cmd.Fence == 0 || s.revision != cmd.Fence {
		return nil, s.unavailable()
	}
	s.active = !s.withdrawing
	return &ActivateResult{}, nil
}

// CommitCommand installs the result of one known publication or admission
// at the fence revision it started from. Install runs with the fence and
// the root state gates held and must not take either; Activate activates
// the fence after it.
type CommitCommand struct {
	Fence    uint64
	Activate bool
	Install  func()
}

// CommitResult reports the commit.
type CommitResult struct{}

// Commit holds the fence for the whole commit. When the fence is still the
// withdrawn, unexhausted nonzero revision the effect started from, it runs
// Install under the root state gate and, for an admission, activates the
// fence unless a withdrawal is under way. Otherwise the known effect crossed a
// withdrawal, or never started from one: the root becomes unknown without a
// further fence step, nothing is installed and ErrCrossed is returned.
func (s *Service) Commit(_ context.Context, cmd CommitCommand) (*CommitResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	if s.active || s.exhausted || cmd.Fence == 0 || s.revision != cmd.Fence {
		s.state.Lock()
		s.unknown = true
		s.state.Unlock()
		return nil, ErrCrossed
	}
	s.state.Lock()
	if cmd.Install != nil {
		cmd.Install()
	}
	s.state.Unlock()
	if cmd.Activate && !s.withdrawing {
		s.active = true
	}
	return &CommitResult{}, nil
}

// AdmissionQuery binds one current admission to one fence revision.
type AdmissionQuery struct {
	Fence   uint64
	Current peer.CurrentTaskAdmission
}

// AdmissionResult is the bound admission.
type AdmissionResult struct {
	Admission peer.CurrentTaskAdmission
}

// Admission returns an admission that is current only while its exact
// fence revision is active. It captures that revision, not a mutable flag:
// a later reactivation never revives an older admitted operation or its
// disclosure. A nil current is refused when the admission is used.
func (s *Service) Admission(_ context.Context, q AdmissionQuery) (*AdmissionResult, error) {
	return &AdmissionResult{Admission: &activated{s: s, fence: q.Fence, current: q.Current}}, nil
}

type activated struct {
	s       *Service
	fence   uint64
	current peer.CurrentTaskAdmission
}

// WithCurrent holds the fence across the inner current check and inspect,
// so a withdrawal waits for a disclosure in progress. WithCurrent itself,
// entry before inspect included, performs no native IO. Under the port's
// contract (peer.CurrentTaskAdmission), only a mutation's
// WithPublication may perform its one workspace-parent mkdir or its final
// file publication, verification or guarded undo inside inspect; all other
// IO stays outside. Inspect never reenters or mutates the root.
func (a *activated) WithCurrent(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
	if a == nil || a.s == nil {
		// Unreachable through Admission, which never returns a nil admission.
		return ErrDependencies
	}
	if a.current == nil || ctx == nil || inspect == nil {
		return a.s.unavailable()
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	a.s.fence.Lock()
	defer a.s.fence.Unlock()
	if !a.s.current(a.fence) {
		return a.s.unavailable()
	}
	return a.current.WithCurrent(ctx, inspect)
}
