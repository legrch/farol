package process

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestDetailsAreUnavailableWithoutAWorker(t *testing.T) {
	h := newConnectorHarness(t)
	scope := connectorScopeDouble()
	result := processdomain.Completion{Scope: scope, Intent: processdomain.Intent{OperationID: "operation"}}
	p := staged{Origin: scope, Result: &result, Publication: "digest"}.Attempt()
	h.stage("operation", p, true)
	h.d.Slots = make(chan struct{})
	query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
	if out, err := NewConnector(h.d).Details(context.Background(), query); err != nil || out.Available || !p.auditFinal || !p.auditStarted {
		t.Fatal("details without a worker", out, err)
	}
}

func TestProjectTerminalDetailsUsesCompleteValidatedOriginal(t *testing.T) {
	result, _, _, _, _ := retainedFixture([]byte("git status clean"), []byte("password=example-secret"))
	result.Observation.OutputLimitReached = false
	filter := func(s string) (string, error) { return s, nil }
	details, ok := projectTerminalDetails(result, ProjectAuditCommand("git status --short", filter), filter, measured{})
	if !ok || details.Command.Text != "git status --short" || details.Stdout.Text != "git status clean" || details.Stderr.Text != "[REDACTED]" {
		t.Fatalf("unexpected projection: %+v, valid=%v", details, ok)
	}
	encoded, err := json.Marshal(details)
	if err != nil || strings.Contains(string(encoded), "example-secret") {
		t.Fatal("secret reached projected details", err)
	}
}

func TestProjectTerminalDetailsWithholdsTruncatedAndUnavailable(t *testing.T) {
	result, _, _, _, _ := retainedFixture([]byte("partial output"), nil)
	filter := func(s string) (string, error) { return s, nil }
	details, ok := projectTerminalDetails(result, ProjectAuditCommand("pwd", filter), filter, measured{})
	if !ok || details.Stdout.State != "unavailable" || details.Stdout.Text != "" || details.Stderr.State != "unavailable" {
		t.Fatal("limited capture exposed a partial stream")
	}
	result.Observation.OutputLimitReached = false
	details, ok = projectTerminalDetails(result, ProjectAuditCommand("pwd", nil), nil, measured{})
	if !ok || details.Command.State != "unavailable" || details.Stdout.State != "unavailable" || details.Stdout.Text != "" {
		t.Fatal("missing filter exposed data")
	}
	result.Observation.StdoutNext++
	if _, ok = projectTerminalDetails(result, AuditCommand{}, nil, measured{}); ok {
		t.Fatal("invalid terminal observation accepted")
	}
}
