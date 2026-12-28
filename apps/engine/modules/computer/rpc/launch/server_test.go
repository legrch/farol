//go:build darwin || linux

package launch

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	mutations "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var ctx = context.Background()

// methodsOf are the desktop methods over the owners, opened as boot does.
func methodsOf(t *testing.T, lifetime Lifetime, raised Fence, held Held) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(lifetime, raised, held).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.LaunchServiceObserveProcedure,
		computerv1connect.LaunchServiceDrainProcedure, computerv1connect.LaunchServiceReleaseProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// product is the owners of one launch root as the core composes them.
type product struct {
	root     string
	lifetime *app.Service
	fence    *fence.Service
}

func compose(t *testing.T) *product {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := files.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := markers.New(root)
	if err != nil {
		t.Fatal(err)
	}
	raised := fence.New(store, time.Now)
	lifetime, err := app.New(repo, fence.Borrow(raised))
	if err != nil {
		t.Fatal(err)
	}
	return &product{root, lifetime, raised}
}

func (p *product) methods(t *testing.T) map[string]envelope.Method {
	t.Helper()
	return methodsOf(t, p.lifetime, p.fence, fence.Keep(p.fence, mutations.Retired{Root: p.root}))
}

// request is one call as the desktop sends it.
func request(name, body string) envelope.Request {
	r := envelope.Request{RequestID: "request", Body: json.RawMessage(body)}
	if name != "computer.launch.observe" {
		r.OperationID = "operation-desktop"
	}
	return r
}

// ask answers one call as status and code, and the JSON of its answer.
func ask(t *testing.T, methods map[string]envelope.Method, name string) (string, string) {
	t.Helper()
	out, err := methods[name].Handle(ctx, request(name, "{}"))
	if err != nil || out == nil {
		t.Fatal(name, out, err)
	}
	return strings.TrimSpace(out.Status + " " + out.Code), string(out.Data)
}

// owners stand for all three owners, count what they are asked and fail as told.
type owners struct {
	calls                                    int
	observe, proof, standing, drain, release error
	recorded                                 bool
	now                                      app.ObserveResult
	proven                                   app.ProofResult
}

func (o *owners) Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error) {
	o.calls++
	return &o.now, o.observe
}

func (o *owners) Proof(context.Context, app.ProofQuery) (*app.ProofResult, error) {
	o.calls++
	return &o.proven, o.proof
}

func (o *owners) Standing(context.Context, fence.StandingQuery) (*fence.StandingResult, error) {
	o.calls++
	if o.standing != nil {
		return nil, o.standing
	}
	return &fence.StandingResult{Recorded: o.recorded}, nil
}

func (o *owners) Drain(context.Context, fence.DrainCommand) (*fence.KeptResult, error) {
	o.calls++
	return &fence.KeptResult{}, o.drain
}

func (o *owners) Release(context.Context, fence.ReleaseKeptCommand) (*fence.ReleaseKeptResult, error) {
	o.calls++
	return &fence.ReleaseKeptResult{}, o.release
}

// faked are the desktop methods over o.
func faked(t *testing.T, o *owners) map[string]envelope.Method {
	t.Helper()
	return methodsOf(t, o, o, o)
}

func TestTheMethodsAreOrderedAndNamed(t *testing.T) {
	methods := faked(t, &owners{})
	if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names,
		[]string{"computer.launch.drain", "computer.launch.observe", "computer.launch.release"}) {
		t.Fatal(names)
	}
	for name, method := range methods {
		if method.Concurrent || wire.RequiresOperationID(name) != (name != "computer.launch.observe") {
			t.Fatal(name)
		}
	}
}

func TestAMalformedDesktopCallChangesNothing(t *testing.T) {
	p := compose(t)
	for name, method := range p.methods(t) {
		for _, request := range []envelope.Request{
			{RequestID: "request", OperationID: "operation-desktop", Body: []byte(`{"extra":true}`)},
			// An effect without its operation, a read with one.
			{RequestID: "request", OperationID: map[bool]string{true: "operation-desktop"}[name == "computer.launch.observe"], Body: []byte("{}")},
		} {
			out, err := method.Handle(ctx, request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, out, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(p.root, "mcp-lifecycle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused call changed the root", err)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	o := &owners{}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, method := range faked(t, o) {
		out, err := method.Handle(gone, request(name, "{}"))
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(name, out, err)
		}
	}
	if o.calls != 0 {
		t.Fatal("an owner was reached", o.calls)
	}
}
