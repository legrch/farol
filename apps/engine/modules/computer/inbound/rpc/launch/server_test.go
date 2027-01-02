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
	"github.com/legrch/netgex/rpc"

	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var ctx = context.Background()

// methodsOf are the desktop methods over the owners, opened as boot does.
func methodsOf(t *testing.T, lifetime Lifetime, raised Fence) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(lifetime, raised).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.LaunchServiceObserveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// product is the owners of one launch root as the core composes them.
type product struct {
	lifetime *lifecyclecap.Capability
	fence    *fencecap.Capability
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
	store, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	raised := fencecap.New(store, time.Now)
	lifetime, err := lifecyclecap.New(repo, raised)
	if err != nil {
		t.Fatal(err)
	}
	return &product{lifetime, raised}
}

func (p *product) methods(t *testing.T) map[string]envelope.Method {
	t.Helper()
	return methodsOf(t, p.lifetime, p.fence)
}

// request is one call as the desktop sends it.
func request(name, body string) envelope.Request {
	r := envelope.Request{
		RequestID: "request",
		Body:      json.RawMessage(body),
	}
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

// owners stand for the two owners, count what they are asked and fail as told.
type owners struct {
	calls    int
	observe  error
	standing error
	recorded bool
	now      capabilityport.LaunchState
}

func (o *owners) Observe(context.Context) (capabilityport.LaunchState, error) {
	o.calls++
	return o.now, o.observe
}

func (o *owners) Standing(context.Context) (bool, error) {
	o.calls++
	if o.standing != nil {
		return false, o.standing
	}
	return o.recorded, nil
}

// faked are the desktop methods over o.
func faked(t *testing.T, o *owners) map[string]envelope.Method {
	t.Helper()
	return methodsOf(t, o, o)
}

func TestTheMethodsAreOrderedAndNamed(t *testing.T) {
	methods := faked(t, &owners{})
	if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names,
		[]string{"computer.launch.observe"}) {
		t.Fatal(names)
	}
	for name, method := range methods {
		if method.Concurrent || wire.RequiresOperationID(name) != (name != "computer.launch.observe") {
			t.Fatal(name)
		}
	}
}

func TestAMalformedDesktopCallReachesNoOwner(t *testing.T) {
	o := &owners{}
	for name, method := range faked(t, o) {
		// An effect without its operation, a read with one.
		unnamed := request(name, "{}")
		unnamed.OperationID = map[bool]string{true: "operation-desktop"}[name == "computer.launch.observe"]
		for _, asked := range []envelope.Request{request(name, `{"extra":true}`), request(name, "[]"), unnamed} {
			out, err := method.Handle(ctx, asked)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || o.calls != 0 {
				t.Fatal(name, out, err, o.calls)
			}
		}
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
