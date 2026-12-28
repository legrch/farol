package codex

import (
	"context"
	"encoding/json"
	"testing"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type answering struct {
	result *app.DiscoverResult
	err    error
	looked int
}

func (a *answering) Discover(context.Context, app.DiscoverQuery) (*app.DiscoverResult, error) {
	a.looked++
	return a.result, a.err
}

func call(t *testing.T, discovery Discovery, request envelope.Request) *envelope.Outcome {
	t.Helper()
	server := connect.NewServer()
	New(discovery).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, taskv1connect.CodexServiceDiscoverProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := Methods(opened)
	method := methods["task.codex.discover"]
	if len(methods) != 1 || !method.Concurrent {
		t.Fatal("the one read must run beside the other calls")
	}
	outcome, err := method.Handle(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestAReadWithAPathOrAnEffectIsRefusedBeforeLooking(t *testing.T) {
	found := &answering{}
	for _, request := range []envelope.Request{
		{Body: json.RawMessage(`{"path":"/tmp/codex"}`)},
		{Body: json.RawMessage(`{}`), OperationID: "effect"},
	} {
		if outcome := call(t, found, request); outcome.Status != "refused" {
			t.Fatal(outcome)
		}
	}
	if found.looked != 0 {
		t.Fatal("looked for a refused request")
	}
}
