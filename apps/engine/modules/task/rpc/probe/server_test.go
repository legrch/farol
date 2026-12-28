package probe

import (
	"context"
	"encoding/json"
	"testing"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type answering struct {
	result *app.CheckResult
	err    error
	asked  []app.CheckQuery
}

func (a *answering) Check(_ context.Context, query app.CheckQuery) (*app.CheckResult, error) {
	a.asked = append(a.asked, query)
	return a.result, a.err
}

func open(t *testing.T, checks Checks) envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(checks).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, taskv1connect.ProbeServiceProbeProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := Methods(opened)
	method := methods["task.codex.probe"]
	if len(methods) != 1 || !method.Concurrent {
		t.Fatal("the one check must run beside the other calls")
	}
	return method
}

func call(t *testing.T, ctx context.Context, checks Checks, request envelope.Request) *envelope.Outcome {
	t.Helper()
	outcome, err := open(t, checks).Handle(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

const named = `{"executablePath":"/link","expected":{"canonicalPath":"/real","sha256":"a"}}`

func TestACheckCarriesTheNameAndWhatASearchRead(t *testing.T) {
	checks := &answering{result: &app.CheckResult{Refused: &codex.Failure{Code: codex.CandidateStale}}}
	call(t, context.Background(), checks, envelope.Request{Body: json.RawMessage(named)})
	call(t, context.Background(), checks, envelope.Request{Body: json.RawMessage(`{"executablePath":"relative"}`)})
	if len(checks.asked) != 2 || checks.asked[0].Path != "/link" || *checks.asked[0].Expected != (codex.Expected{Path: "/real", SHA256: "a"}) ||
		checks.asked[1].Path != "relative" || checks.asked[1].Expected != nil {
		t.Fatal(checks.asked)
	}
}

func TestAnAnswerIsSpelledAsTheWireSaysIt(t *testing.T) {
	for want, result := range map[string]*app.CheckResult{
		`{"status":"refused","code":"CODEX_HOST_DISCOVERY_CANDIDATE_STALE"}`: {Refused: &codex.Failure{Code: codex.CandidateStale}},
		`{"status":"refused","code":"CODEX_HOST_INCOMPATIBLE","check":"CODEX_HOST_SCHEMA_UNSAFE","version":"1.2.3"}`: {Refused: &codex.Failure{
			Code: codex.Incompatible, Detail: codex.SchemaUnsafe, Version: "1.2.3"}},
	} {
		outcome := call(t, context.Background(), &answering{result: result}, envelope.Request{Body: json.RawMessage(named)})
		if outcome.Status != "ok" {
			t.Fatal(outcome)
		}
		same(t, outcome.Data, want)
	}
}

func TestAnEffectOrAnUnknownBodyRunsNothing(t *testing.T) {
	checks := &answering{}
	for _, request := range []envelope.Request{
		{Body: json.RawMessage(`{"executablePath":"/a","scratchRoot":"/tmp"}`)},
		{Body: json.RawMessage(named), OperationID: "effect"},
	} {
		if outcome := call(t, context.Background(), checks, request); outcome.Status != "refused" {
			t.Fatal(outcome)
		}
	}
	gone, leave := context.WithCancel(context.Background())
	leave()
	if outcome, err := open(t, checks).Handle(gone, envelope.Request{Body: json.RawMessage(named)}); err == nil {
		t.Fatal(outcome)
	}
	if len(checks.asked) != 0 {
		t.Fatal("something ran")
	}
}
