//go:build darwin || linux

package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// private makes a directory of this user alone and removes it at the end.
func private(t *testing.T, parent, pattern string) string {
	t.Helper()
	made, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(made) })
	root, err := filepath.EvalSymlinks(made)
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// product is the real engine side: the connector listener over the lifecycle
// owners of one launch root, as the core composes them.
type product struct {
	lifetime *lifecyclecap.Capability
	listener clientport.ConnectorTransport
	file     string
	digest   string
	// held, when set, keeps a write under way until it is closed.
	entered chan struct{}
	held    chan struct{}
	mu      sync.Mutex
	writes  int
}

// member opens the membership of one connection as boot does.
func member(membership *lifecyclerpc.Server) (map[string]envelope.Method, error) {
	connectServer := connect.NewServer()
	membership.Register(connectServer)
	opened, err := rpc.Bind(connectServer, invocation.Name, computerv1connect.MemberServiceJoinProcedure,
		computerv1connect.MemberServiceLeaveProcedure, computerv1connect.MemberServiceObserveProcedure)
	return lifecyclerpc.Methods(opened), err
}

func compose(t *testing.T) *product {
	t.Helper()
	ctx := bounded(t)
	root := private(t, t.TempDir(), "root-")
	store, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	raised := fencecap.New(store, time.Now)
	lifetime, err := lifecyclecap.New(repository, raised)
	if err != nil {
		t.Fatal(err)
	}
	p := &product{
		lifetime: lifetime,
		entered:  make(chan struct{}, 1),
	}
	methods := map[string]envelope.Method{
		"computer.workspace.list": {Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
			return &envelope.Outcome{
				Status: "ok",
				Data:   r.Body,
			}, nil
		}},
		"computer.workspace.write": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			p.mu.Lock()
			p.writes++
			p.mu.Unlock()
			if p.held != nil {
				p.entered <- struct{}{}
				<-p.held
			}
			return &envelope.Outcome{Status: "ok"}, nil
		}},
	}
	binding := wire.ComputerConnectorBinding{
		BuildId:             "build",
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           "runtime",
		ConnectorGeneration: "1",
	}
	sessions := lifecyclerpc.Sessions(func() (lifecyclerpc.Membership, lifecyclerpc.Bind) {
		member := lifecyclesvc.New(lifecyclesvc.Deps{
			Gate:     &sync.Mutex{},
			Root:     lifetime,
			Fence:    raised,
			Timers:   clock.System{},
			Patience: 20 * time.Millisecond,
		})
		return member, func(run func(context.Context, lifecyclesvc.Under)) lifecyclesvc.Serving {
			return lifecyclesvc.For(member, run)
		}
	}, member)
	serving, cancel := context.WithCancel(context.Background())
	started, err := connectorrpc.Listen(connectorrpc.Published(), sessions)(serving, binding, methods)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	p.listener = transportOf(binding, started)
	t.Cleanup(func() {
		defer cancel()
		closing, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := p.listener.Close(closing); err != nil {
			t.Error(err)
		}
		p.listener.Retire()
	})
	data, err := Codec{}.EncodeLaunch(clientport.EncodeLaunchParams{
		Opened:        opened(p.listener.Endpoint()),
		LifecycleRoot: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	launch, err := p.listener.PublishLaunch(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	p.file, p.digest = launch.File, launch.Digest
	now, err := lifetime.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := lifetime.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: p.digest,
		Seen:   now,
	}); err != nil {
		t.Fatal(err)
	}
	return p
}

func opened(endpoint connector.Endpoint) connector.Opened {
	return connector.Opened{
		Endpoint:             endpoint,
		AdmissionOperationID: "admission",
		Commands:             "workspace",
		Execution: identity.Execution{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        "task",
			TaskEpoch:     "1",
			ParticipantID: "participant",
			TurnID:        "turn",
			Generation:    "1",
		},
	}
}

func write(operation string) clientport.MemberCall {
	return clientport.MemberCall{
		Method:      "computer.workspace.write",
		OperationID: operation,
		Body:        []byte(`{}`),
	}
}

func list(body string) clientport.MemberCall {
	return clientport.MemberCall{
		Method: "computer.workspace.list",
		Body:   []byte(body),
	}
}

// kind requires a classified failure that never names the token.
func kind(t *testing.T, err error, want failure.Kind, token string) {
	t.Helper()
	var known *failure.Error
	if !errors.As(err, &known) || failure.Of(err) != want {
		t.Fatalf("want failure kind %d, got %d %v", want, failure.Of(err), err)
	}
	if token != "" {
		for cause := err; cause != nil; cause = errors.Unwrap(cause) {
			if strings.Contains(cause.Error(), token) {
				t.Fatal("an error names the token")
			}
		}
	}
}

func TestTheRealEngineAdmitsAndReleasesAMember(t *testing.T) {
	p := compose(t)
	ctx := bounded(t)
	launch, err := Entry{}.Load(p.file)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := p.listener.Endpoint()
	sum := sha256.Sum256(mustRead(t, p.file))
	if launch.Opened.Endpoint != endpoint || launch.SHA256 != p.digest || launch.SHA256 != hex.EncodeToString(sum[:]) ||
		launch.LifecycleRoot == "" {
		t.Fatal("the launch does not name what was published")
	}
	member, err := Entry{Timers: clock.System{}}.Open(ctx, launch.Opened.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer member.Close()
	for _, name := range []string{"computer.member.join", "computer.workspace.list"} {
		if !strings.Contains(strings.Join(member.Capabilities(), " "), name) {
			t.Fatal("capability missing", name)
		}
	}
	// Nothing is served before the join, and the engine says so.
	answer, err := member.Call(ctx, list(`{}`))
	if err != nil || answer.Status != "refused" || answer.Code == "" {
		t.Fatal("a call before the join", answer, err)
	}
	kind(t, member.Join(ctx, strings.Repeat("0", 64)), failure.Refused, endpoint.Token)
	if err := member.Join(ctx, launch.SHA256); err != nil {
		t.Fatal(err)
	}
	kind(t, member.Join(ctx, launch.SHA256), failure.Refused, endpoint.Token)
	if stopping, err := member.Observe(ctx, func() {}); err != nil || stopping {
		t.Fatal("observe", stopping, err)
	}
	answer, err = member.Call(ctx, list(`{"n":1}`))
	if err != nil || answer.Status != "ok" || string(answer.Data) != `{"n":1}` {
		t.Fatal("list", answer, err)
	}

	// A write given up while the engine runs it: unknown, never sent again, its
	// late answer dropped, and the leave waits for it.
	p.held = make(chan struct{})
	giving, give := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() {
		_, err := member.Call(giving, write("op-1"))
		ended <- err
	}()
	<-p.entered
	give()
	err = <-ended
	kind(t, err, failure.Unknown, endpoint.Token)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cause", err)
	}
	left := make(chan error, 1)
	go func() { left <- departed(member.Leave(ctx, false)) }()
	close(p.held)
	if err := <-left; err != nil {
		t.Fatal("leave", err)
	}
	if p.writes != 1 {
		t.Fatal("writes", p.writes)
	}
	kind(t, departed(member.Leave(ctx, false)), failure.Refused, endpoint.Token)
	_, err = member.Call(ctx, list(`{}`))
	kind(t, err, failure.Refused, endpoint.Token)
	if err := member.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTheRealEngineSaysThatAStopArrived(t *testing.T) {
	p := compose(t)
	ctx := bounded(t)
	member, err := Entry{Timers: clock.System{}}.Open(ctx, p.listener.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer member.Close()
	if err := member.Join(ctx, p.digest); err != nil {
		t.Fatal(err)
	}
	if _, err := p.lifetime.BeginStop(ctx); err != nil {
		t.Fatal(err)
	}
	if stopping, err := member.Observe(ctx, func() {}); err != nil || !stopping {
		t.Fatal("observe", stopping, err)
	}
	answer, err := member.Call(ctx, write("op-1"))
	if err != nil || answer.Status != "refused" {
		t.Fatal("a write after a Stop", answer, err)
	}
	if err := departed(member.Leave(ctx, false)); err != nil {
		t.Fatal(err)
	}
}

// A listener that goes away ends the connection.
func TestTheRealEngineClosingEndsTheMember(t *testing.T) {
	p := compose(t)
	ctx := bounded(t)
	member, err := Entry{Timers: clock.System{}}.Open(ctx, p.listener.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer member.Close()
	if err := p.listener.Close(ctx); err != nil {
		t.Fatal(err)
	}
	<-member.Done()
	_, err = member.Call(ctx, list(`{}`))
	kind(t, err, failure.Unavailable, "")
}

func mustRead(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func encoded(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
