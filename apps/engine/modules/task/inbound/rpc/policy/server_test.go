package policy

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// composeService builds the real decoder, digester and service exactly as boot does.
func composeService() (*policy.Service, policyclient.JSONDecoder) {
	decoder := policyclient.JSONDecoder{}
	return policy.New(decoder, policyclient.SHA256Digester{}, []string{"codex"}), decoder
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
	service, decoder := composeService()
	return served(t, policy.NewCatalogue(service, decoder))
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
	resolved  *policy.ResolveResult
	described *policy.DescribeResult
	fails     error
}

func (r *recorder) Resolve(context.Context, policy.ResolveQuery) (*policy.ResolveResult, error) {
	r.asked++
	return r.resolved, r.fails
}

func (r *recorder) Describe(context.Context, policy.DescribeQuery) (*policy.DescribeResult, error) {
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
	out, err := methods[name].Handle(ctx, envelope.Request{RequestID: "request", Body: []byte(bodies[name][0])})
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
	ready := &policy.ResolveResult{Status: policy.Ready}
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
