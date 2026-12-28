package delegation

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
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
		return nil, &Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	return &Surface[T]{profile: profile, budget: budget.New(time.Now, context.WithDeadline), handles: handles}, nil
}

// SelectCodex is trusted composition, not a wire method. It returns only the
// address of the selected facade; selection remains lazy and does not dispatch.
func (s *Surface[T]) SelectCodex(ctx context.Context, input T) (*wire.TaskHandle, error) {
	if s == nil || s.profile == nil || s.profile.Available(ctx) != nil {
		return nil, &Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	id, err := envelope.NewID()
	if err != nil {
		return nil, &Failure{Code: "TASK_RUNTIME_UNAVAILABLE"}
	}
	// Selection can wait on the parent owner. Do not hold the address map
	// mutex across that work; the profile bounds its selected routes to 4096.
	g, err := s.profile.SelectCodex(ctx, input)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, &Failure{Code: "TASK_RUNTIME_UNAVAILABLE"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.profile.Available(ctx); err != nil {
		return nil, &Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	if len(s.handles) >= 4096 || s.handles[id] != nil {
		return nil, &Failure{Code: "TASK_RUNTIME_UNAVAILABLE"}
	}
	s.handles[id] = g
	return &wire.TaskHandle{HandleId: id}, nil
}

func (s *Surface[T]) Methods() map[string]envelope.Method {
	if s == nil || s.profile == nil {
		return nil
	}
	shapes := map[string]string{
		"task.resolve":          "TaskRoutedRequest",
		"task.create":           "TaskRoutedCreate",
		"task.continue":         "TaskRoutedContinue",
		"task.resume":           "TaskRoutedResume",
		"task.message":          "TaskRoutedMessage",
		"task.observe":          "TaskRoutedRequest",
		"task.status":           "TaskRoutedDispatchRequest",
		"task.result":           "TaskRoutedDispatchRequest",
		"task.operation.status": "TaskRoutedOperationRequest",
		"task.observation.read": "TaskRoutedObservationRequest",
	}
	methods := make(map[string]envelope.Method, len(shapes))
	for name, shape := range shapes {
		methods[name] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if wire.RequiresOperationID(name) != (r.OperationID != "") || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
				return envelope.InvalidRequest()
			}
			if s.profile.Available(ctx) != nil {
				return wireFailure(refusal(&Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}))
			}
			var in struct {
				HandleID       string          `json:"handleId"`
				Request        json.RawMessage `json:"request"`
				DeadlineMillis string          `json:"deadlineMillis"`
			}
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			if wire.RequiresOperationID(name) {
				// This absolute timestamp includes time in the desktop queue. Never
				// start a fresh relative budget when a handler finally gets control.
				var cancel context.CancelFunc
				var err error
				ctx, cancel, err = s.budget.Effect(ctx, in.DeadlineMillis)
				if err != nil {
					if err == task.ErrInvalid {
						return envelope.InvalidRequest()
					}
					return wireFailure(refusal(err))
				}
				defer cancel()
			}
			s.mu.Lock()
			g := s.handles[in.HandleID]
			s.mu.Unlock()
			if g == nil {
				return wireFailure(&Failure{Code: "TASK_NOT_FOUND"})
			}
			// Retained facade checks its own captured Task scope and authority.
			// Delegation does not reselect from IDs, journal contents or EOF.
			inner := r
			inner.Body = in.Request
			if len(inner.Body) == 0 {
				inner.Body = json.RawMessage(`{}`)
			}
			return g.Methods()[name].Handle(ctx, inner)
		}}
	}
	return methods
}
