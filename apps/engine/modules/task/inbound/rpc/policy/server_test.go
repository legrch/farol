package policy

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// composeService builds the real decoder, digester and service exactly as boot does.
func composeService() Owner {
	decoder := policyclient.JSONDecoder{}
	rules := policycap.New(policycap.Deps{
		Decoder:   decoder,
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
	return policysvc.New(policysvc.Deps{
		Policy:    rules,
		Catalogue: decoder,
	})
}

// served are the methods over owner, opened as boot does.
func served(t *testing.T, owner Owner) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, taskv1connect.PolicyServiceResolveProcedure, taskv1connect.PolicyServiceDescribeProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// registry is the production method set, so every outcome test reaches its
// handler through the real registration.
func registry(t *testing.T) map[string]envelope.Method {
	t.Helper()
	service := composeService()
	return served(t, service)
}

func TestModelMethodSetIsClosedAndConcurrent(t *testing.T) {
	methods := registry(t)
	if len(methods) != 2 {
		t.Fatalf("method set = %v, want exactly task.model.resolve and task.models.describe", methods)
	}
	for _, name := range []string{"task.model.resolve", "task.models.describe"} {
		method, ok := methods[name]
		if !ok || !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
			t.Fatalf("%s = %#v", name, method)
		}
	}
}

// recorder counts the asks of an owner and answers each with what it holds.
type recorder struct {
	asked     int
	resolved  *policysvc.ResolvePolicyResult
	described *policysvc.DescribePolicyResult
	fails     error
}

func (r *recorder) ResolvePolicy(context.Context, policysvc.ResolvePolicyQuery) (*policysvc.ResolvePolicyResult, error) {
	r.asked++
	return r.resolved, r.fails
}

func (r *recorder) DescribePolicy(context.Context, policysvc.DescribePolicyQuery) (*policysvc.DescribePolicyResult, error) {
	r.asked++
	return r.described, r.fails
}

// bodies is one admitted body of each method, and the code it fails with.
var bodies = map[string][2]string{
	"task.model.resolve":   {`{"revision":"1","config":null,"selection":{}}`, "TASK_MODEL_POLICY_UNAVAILABLE"},
	"task.models.describe": {`{"revision":"1","config":null,"harness":"codex","catalogue":{}}`, "TASK_MODEL_CATALOGUE_UNAVAILABLE"},
}

func unavailable(t *testing.T, ctx context.Context, methods map[string]envelope.Method, name string) {
	t.Helper()
	out, err := methods[name].Handle(ctx, envelope.Request{
		RequestID: "request",
		Body:      []byte(bodies[name][0]),
	})
	if err != nil || out == nil || out.Status != "unavailable" || out.Code != bodies[name][1] || out.Data != nil {
		t.Fatal(name, out, err)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name := range bodies {
		unavailable(t, gone, methods, name)
	}
	if owner.asked != 0 {
		t.Fatal(owner.asked)
	}
}

// A failure of the owner, or an answer that lacks what it promises, is the
// method's own unavailability.
func TestAFailureOfTheOwnerIsUnavailable(t *testing.T) {
	ready := &policysvc.ResolvePolicyResult{Status: policy.Ready}
	for _, owner := range []*recorder{{fails: errors.New("lost")}, {resolved: ready}, {}} {
		methods := served(t, owner)
		for name := range bodies {
			unavailable(t, t.Context(), methods, name)
		}
		if owner.asked != 2 {
			t.Fatal(owner.asked)
		}
	}
}
