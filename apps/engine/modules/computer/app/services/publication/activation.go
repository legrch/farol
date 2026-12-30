package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// withdraw deactivates the fence and advances it. The last revision
// exhausts it.
func (s *Service) withdraw() (uint64, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	revision, ok := s.activation.Withdraw()
	if !ok {
		return 0, s.unavailable()
	}
	return revision, nil
}

// current reports, with the fence gate held, whether fence is the active
// unexhausted revision and no withdrawal is under way.
func (s *Service) current(fence uint64) bool {
	return s.activation.Current(fence)
}

// bar makes every reader refuse at once, while the fence stays where an
// admission under way started from.
func (s *Service) bar() {
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	s.activation.Bar()
	s.admissionBarred = true
}

// published ends the bar for a publication that started after it. The caller
// holds the fence and state gates.
func (s *Service) published(fence uint64) {
	s.activation.Published(fence)
	s.admissionBarred = s.activation.Withdrawing
}

// admission returns an admission that is current only while its exact
// fence revision is active. It captures that revision, not a mutable flag:
// a later reactivation never revives an older admitted operation or its
// disclosure. A nil current is refused when the admission is used.
func (s *Service) admission(fence uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	return &activated{s: s, fence: fence, current: current}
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
func (a *activated) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if a == nil || a.s == nil {
		// Unreachable through admission, which never returns a nil admission.
		return errDependencies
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
