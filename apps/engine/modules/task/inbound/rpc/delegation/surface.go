package delegation

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Profile is the backend lifetime a surface routes for. T is its trusted turn
// selection, which the surface passes through without reading.
type Profile[T any] interface {
	Available(context.Context) error
	SelectCodex(context.Context, T) (*Ingress, error)
}

// Surface routes an opaque handle to an already selected Task/turn facade.
// The trusted Root selects the original profile, authority and parent. Neither
// the handle nor a request body can create an Owner, select a provider or grant
// admission. One surface belongs to the same profile/backend as its Server.
// NativeRuntime registration still requires actual trusted selection producers.
type Surface[T any] struct {
	profile Profile[T]
	budget  *budget.Capability
	mu      sync.Mutex
	handles map[string]*Ingress
}

// NewSurface retains its addresses in the map composition allocates for it. Only
// the surface writes that map, under its own lock.
func NewSurface[T any](profile Profile[T], handles map[string]*Ingress) (*Surface[T], error) {
	if profile == nil || handles == nil || profile.Available(context.Background()) != nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	return &Surface[T]{profile: profile, budget: budget.New(time.Now, context.WithDeadline), handles: handles}, nil
}

// SelectCodex is trusted composition, not a wire method. It returns only the
// address of the selected facade; selection remains lazy and does not dispatch.
func (s *Surface[T]) SelectCodex(ctx context.Context, input T) (*wire.TaskHandle, error) {
	return s.selectTurn(ctx, input, nil)
}

func (s *Surface[T]) selectTurn(ctx context.Context, input T, confirm func() error) (*wire.TaskHandle, error) {
	if s == nil || s.profile == nil || s.profile.Available(ctx) != nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	id, err := envelope.NewID()
	if err != nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	// Selection can wait on the parent owner. Do not hold the address map
	// mutex across that work; the profile bounds its selected routes to 4096.
	g, err := s.profile.SelectCodex(ctx, input)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	if confirm != nil {
		if err := confirm(); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.profile.Available(ctx); err != nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	if len(s.handles) >= 4096 || s.handles[id] != nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	s.handles[id] = g
	return &wire.TaskHandle{HandleId: id}, nil
}

// Composed tells whether there is a surface over a profile, whose methods can be
// served.
func (s *Surface[T]) Composed() bool { return s != nil && s.profile != nil }

// turn is the facade behind a handle, while the profile is available. The
// retained facade checks its own captured Task scope and authority: nothing is
// reselected from IDs, journal contents or EOF.
func (s *Surface[T]) turn(ctx context.Context, handle string) (*Ingress, error) {
	if s.profile.Available(ctx) != nil {
		return nil, &Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	return s.held(handle)
}

// effect is turn for a change, and the context the change has until its deadline.
// This absolute timestamp includes time in the desktop queue. Never start a fresh
// relative budget when a handler finally gets control.
func (s *Surface[T]) effect(ctx context.Context, handle, deadlineMillis string) (*Ingress, context.Context, context.CancelFunc, error) {
	if s.profile.Available(ctx) != nil {
		return nil, nil, nil, &Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	bounded, cancel, err := s.budget.Effect(ctx, deadlineMillis)
	if err != nil {
		if err == task.ErrInvalid {
			return nil, nil, nil, errRequest
		}
		return nil, nil, nil, failure(err)
	}
	g, err := s.held(handle)
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	return g, bounded, cancel, nil
}

func (s *Surface[T]) held(handle string) (*Ingress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.handles[handle]
	if g == nil {
		return nil, &Failure{Code: "TASK_NOT_FOUND"}
	}
	return g, nil
}
