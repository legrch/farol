package task_test

// CPU scheduling witness: hold the real Task current gate, wait until this
// exact dispatch goroutine is blocked on it, withdraw the actual Chat parent,
// then release the gate. Stack inspection observes only this Go test process;
// it neither probes a host process nor relies on a fixed sleep for ordering.
import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func TestTaskProfileParentWithdrawalDuringTaskGateWaitPreventsSend(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	factory := f.profile.clients.New
	var route *taskrepo.Route
	var armed atomic.Bool
	monitorDone := make(chan error, 1)
	f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
			if armed.CompareAndSwap(false, true) {
				held, release := make(chan struct{}), make(chan struct{})
				holderDone := make(chan error, 1)
				go func() {
					holderDone <- route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
						close(held)
						<-release // Controlled scheduler stall, no provider IO.
						if current == nil {
							return errors.New("controlled Task gate was not active")
						}
						return nil
					})
				}()
				<-held
				go func() {
					err := taskProfileWaitForDispatchGate()
					if err == nil {
						err = f.chat.end(f.parent)
					}
					close(release)
					monitorDone <- errors.Join(err, <-holderDone)
				}()
			}
			return dispatch(ctx, original)
		})
	}
	g := f.selectTurn(t, 1)
	route = f.route(t, f.input.Scope)
	_, _ = g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "do not send after the parent ended during Task wait"})
	select {
	case err := <-monitorDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("controlled gate monitor did not finish")
	}
	if f.task.Pipe.Count("thread/start") != 0 || f.task.Pipe.Count("turn/start") != 0 {
		t.Fatalf("parent withdrawn during Task gate wait still dispatched: thread=%d turn=%d", f.task.Pipe.Count("thread/start"), f.task.Pipe.Count("turn/start"))
	}
	op, err := f.task.Store.Lookup(ctx, "create")
	if err != nil || op == nil || op.Settled || op.Receipt.State != task.Uncertain {
		t.Fatal("original pending uncertainty was lost", op, err)
	}
	_, _ = g.Create(ctx, "fresh-id", taskfixture.TaskIngressCreateRequest{Message: "no replacement"})
	if f.task.Pipe.Count("thread/start") != 0 || f.task.Pipe.Launches.Load() != 1 {
		t.Fatal("withdrawn original operation retried or client replaced")
	}
}

// The route is asked last and waits for nothing: with the Task gate held from the
// parent read on, the write still leaves at once. A check that waited would let
// the withdrawal made during that wait go unnoticed.
func TestTaskProfileFinalRouteCheckDoesNotWaitForTheHeldTaskGate(t *testing.T) {
	for _, cut := range []string{"parent", "journal"} {
		t.Run(cut, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			ctx := context.Background()
			order := &taskProfileOrder{AdmissionJournal: f.task.Store, Authority: f.task.Authority, t: t, free: func() bool { return true }}
			f.input.Authority = order
			factory := f.profile.clients.New
			var armed atomic.Bool
			f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
				return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
					order.armed = armed.CompareAndSwap(false, true)
					defer func() { order.armed = false }()
					return dispatch(ctx, original)
				})
			}
			g := f.selectTurn(t, 1)
			route := f.route(t, f.input.Scope)
			waited, sent := make(chan bool, 1), make(chan int, 1)
			monitorDone := make(chan error, 1)
			order.onRead = func() {
				held, release := make(chan struct{}), make(chan struct{})
				holderDone := make(chan error, 1)
				go func() {
					holderDone <- route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
						close(held)
						<-release
						if current == nil {
							return errors.New("controlled Task gate was not active")
						}
						return nil
					})
				}()
				<-held
				go func() {
					blocked, err := taskProfileRouteCheckOrWrite(f)
					waited <- blocked
					if cut == "parent" {
						err = errors.Join(err, f.chat.end(f.parent))
					} else {
						f.task.Store.Broken.Store(true)
					}
					sent <- f.task.Pipe.Count("thread/start")
					close(release)
					monitorDone <- errors.Join(err, <-holderDone)
				}()
			}
			_, _ = g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "one write at most"})
			select {
			case err := <-monitorDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("controlled gate monitor did not finish")
			}
			before := <-sent
			if f.task.Pipe.Count("thread/start") != before || f.task.Pipe.Count("turn/start") != 0 {
				t.Fatal("write after the withdrawal", before, f.task.Pipe.Count("thread/start"), f.task.Pipe.Count("turn/start"))
			}
			if <-waited || before != 1 {
				t.Fatal("final route check waited for the Task gate", before)
			}
			f.task.Store.Broken.Store(false)
			op, err := f.task.Store.Lookup(ctx, "create")
			if err != nil || op == nil || op.Settled || op.Receipt.State != task.Uncertain {
				t.Fatal("original pending uncertainty was lost", op, err)
			}
		})
	}
}

// taskProfileRouteCheckOrWrite reports whether the final route check blocked on
// the gate, or returns once the write reached the provider double.
func taskProfileRouteCheckOrWrite(f *taskProfileTestFixture) (bool, error) {
	deadline := time.Now().Add(2 * time.Second)
	buffer := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		if f.task.Pipe.Count("thread/start") != 0 {
			return false, nil
		}
		for _, stack := range strings.Split(string(buffer[:runtime.Stack(buffer, true)]), "\n\n") {
			if strings.Contains(stack, "apps/engine/modules/task/infra/repos/task.(*Route).Sendable") && strings.Contains(stack, "[sync.Mutex.Lock]") {
				return true, nil
			}
		}
		runtime.Gosched()
	}
	return false, errors.New("neither a blocked route check nor a write")
}

func taskProfileWaitForDispatchGate() error {
	deadline := time.Now().Add(2 * time.Second)
	buffer := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		for _, stack := range strings.Split(string(buffer[:runtime.Stack(buffer, true)]), "\n\n") {
			if strings.Contains(stack, "apps/engine/modules/task/app/services/profile.(*Service).recheckDispatch") &&
				strings.Contains(stack, "apps/engine/modules/task/infra/repos/task.(*Route).WithCurrent") &&
				strings.Contains(stack, "[sync.Mutex.Lock]") {
				return nil
			}
		}
		runtime.Gosched()
	}
	return errors.New("original dispatch did not reach the held Task current gate")
}
