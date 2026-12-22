package container

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/transport/desktop"
)

func TestProcessTerminalAuditReadsOnlyOriginalPublishedFacts(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	build, runtime := journal.scope.Host.BuildID, journal.scope.Host.RuntimeID
	if _, ok := s.processTerminalAudit(start.OperationID, build, runtime); ok {
		t.Fatal("running result was projected")
	}
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	audit, ok := s.processTerminalAudit(start.OperationID, build, runtime)
	if !ok || audit.OperationID != start.OperationID || audit.BuildID != build || audit.RuntimeID != runtime || !audit.RootWaited || !audit.OutputDrained {
		t.Fatal("original terminal facts unavailable")
	}
	for _, candidate := range [][3]string{{"other", build, runtime}, {start.OperationID, "other", runtime}, {start.OperationID, build, "other"}} {
		if _, ok := s.processTerminalAudit(candidate[0], candidate[1], candidate[2]); ok {
			t.Fatal("foreign reference disclosed facts")
		}
	}
	if child.spawns != 1 || publisher.publishes != 1 {
		t.Fatal("observation retried an effect")
	}
}

func TestProcessAuditHostMethodDoesNotDiscloseRawOutput(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	s.AuditFilter = nil // Explicitly exercise the unavailable-filter path.
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	request := wire.ComputerProcessAuditRequest{OperationId: start.OperationID, BuildId: journal.scope.Host.BuildID, RuntimeId: journal.scope.Host.RuntimeID}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{Body: body})
	if err != nil || out.Status != "ok" || wire.Validate("ComputerProcessAuditResult", out.Data) != nil || strings.Contains(string(out.Data), `"text":"saved"`) || strings.Contains(string(out.Data), `"text":"err"`) {
		t.Fatal("invalid audit response or disclosure", err)
	}
	var result wire.ComputerProcessAuditResult
	if json.Unmarshal(out.Data, &result) != nil || result.State != "observed" || result.Fact == nil || result.Fact.OperationId != start.OperationID || result.Fact.AuditDetails == nil || result.Fact.AuditDetails.Stdout.State != "unavailable" {
		t.Fatal("missing original audit observation")
	}
	request.RuntimeId = "other"
	body, _ = json.Marshal(request)
	out, err = s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{Body: body})
	result = wire.ComputerProcessAuditResult{}
	if err != nil || json.Unmarshal(out.Data, &result) != nil || result.State != "not_observed" || result.Fact != nil {
		t.Fatal("foreign runtime was disclosed")
	}
}

func TestProcessTerminalAuditDoesNotPromoteLostPublication(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64), err: errors.New("ack lost")}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	if _, ok := s.processTerminalAudit(start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID); ok {
		t.Fatal("lost publication acknowledgement was promoted")
	}
}

func TestProcessAuditProjectsOriginalDetailsOnce(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	calls := 0
	s.AuditFilter = func(value string) (string, error) { calls++; return value, nil }
	command := processsvc.ProjectAuditCommand("git status", s.AuditFilter)
	start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "audit-process", "call", child.selectLaunch, command)
	if err != nil || start == nil {
		t.Fatal("process did not start")
	}
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	first, ok := s.processTerminalAuditDetails(context.Background(), start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
	if !ok || first.Command.Text != "git status" || first.Stdout.Text != "saved" || first.Stderr.Text != "err" {
		t.Fatal("missing filtered process details")
	}
	after := calls
	second, ok := s.processTerminalAuditDetails(context.Background(), start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
	if !ok || second != first || calls != after || child.spawns != 1 {
		t.Fatal("observation was repeated")
	}
	if _, ok := s.processTerminalAuditDetails(context.Background(), start.OperationID, journal.scope.Host.BuildID, "foreign"); ok {
		t.Fatal("foreign runtime disclosed details")
	}
}

func TestSlowAuditFilterDoesNotHoldExecutionOrTerminalObservation(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	gate := make(chan struct{})
	s.AuditFilter = func(value string) (string, error) { <-gate; return value, nil }
	closed := false
	t.Cleanup(func() {
		if !closed {
			close(gate)
		}
	})
	startAt := time.Now()
	command := s.auditCommandProjection(context.Background(), "private input")
	if time.Since(startAt) > time.Second {
		t.Fatal("slow command filter held execution")
	}
	start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "slow-audit", "call", child.selectLaunch, command)
	if err != nil || start == nil {
		t.Fatal("slow filter prevented process start")
	}
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	startAt = time.Now()
	_, ok := s.processTerminalAuditDetails(context.Background(), start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
	if ok || time.Since(startAt) > time.Second {
		t.Fatal("slow filter held terminal observation")
	}
	if _, ok := s.processTerminalAudit(start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID); !ok {
		t.Fatal("slow filter hid terminal metadata")
	}
	close(gate)
	closed = true
	s.mutations().fixture().Gate().Lock()
	auditDone := processsvc.Inspect(s.mutations().fixture().Records()[start.OperationID].Process).AuditDone
	s.mutations().fixture().Gate().Unlock()
	select {
	case <-auditDone:
	case <-time.After(time.Second):
		t.Fatal("late filter did not settle")
	}
	if _, ok := s.processTerminalAuditDetails(context.Background(), start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID); ok {
		t.Fatal("late filter replaced finalized unavailable details")
	}
}

func TestAuditHostMethodNeverTransportsRawProcessSecrets(t *testing.T) {
	for _, filterAvailable := range []bool{false, true} {
		s, _, journal, child, _ := connectorProcessFixture(t)
		publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
		s.mutations().dependencies.Repository = publisher
		child.stdoutData, child.stderrData = []byte("password=PRIVATE-STDOUT"), []byte("token=PRIVATE-STDERR")
		if !filterAvailable {
			s.AuditFilter = nil
		}
		command := processsvc.ProjectAuditCommand("password=PRIVATE-COMMAND", s.AuditFilter)
		start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "secret-audit", "call", child.selectLaunch, command)
		if err != nil || start == nil {
			t.Fatal("process did not start")
		}
		child.terminal = true
		done := processCollectionDone(s, start.OperationID)
		close(child.completed)
		awaitProcessCollectionDone(t, done)
		body, err := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: start.OperationID, BuildId: journal.scope.Host.BuildID, RuntimeId: journal.scope.Host.RuntimeID})
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{Body: body})
		if err != nil || result.Status != "ok" || wire.Validate("ComputerProcessAuditResult", result.Data) != nil || strings.Contains(string(result.Data), "PRIVATE-") {
			t.Fatal("audit transport exposed source material")
		}
	}
}

func TestProductionAuditHostMethodMasksLibraryCredential(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	secret := "ghp_" + strings.Repeat("A", 30)
	child.stdoutData, child.stderrData = []byte("credential "+secret), []byte("fatal: not a git repository\n")
	command := s.auditCommandProjection(context.Background(), "git status")
	start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "production-audit", "call", child.selectLaunch, command)
	if err != nil || start == nil {
		t.Fatal("process did not start")
	}
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	body, err := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: start.OperationID, BuildId: journal.scope.Host.BuildID, RuntimeId: journal.scope.Host.RuntimeID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{Body: body})
	var result wire.ComputerProcessAuditResult
	if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || result.Fact == nil || result.Fact.AuditDetails == nil {
		t.Fatal("original terminal audit unavailable")
	}
	if strings.Contains(string(out.Data), secret) || result.Fact.AuditDetails.Stdout.Text == nil || *result.Fact.AuditDetails.Stdout.Text != "[REDACTED]" || result.Fact.AuditDetails.Stderr.Text == nil || *result.Fact.AuditDetails.Stderr.Text != string(child.stderrData) {
		t.Fatal("production audit did not protect the secret and retain the diagnostic")
	}
}

// An owner observation may only transport already filtered command and output.
func TestAuditHostMasksCredentialArgumentsBeforeTransport(t *testing.T) {
	for _, value := range []string{"curl " + "-ufake:FAKE_SECRET example.test", "--auth FAKE_SECRET", "ftp://fake:FAKE_SECRET@example.test"} {
		s, _, journal, child, _ := connectorProcessFixture(t)
		publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
		s.mutations().dependencies.Repository = publisher
		child.stdoutData = []byte(value)
		command := s.auditCommandProjection(context.Background(), value)
		start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "credential-audit", "call", child.selectLaunch, command)
		if err != nil || start == nil {
			t.Fatal("process did not start")
		}
		child.terminal = true
		done := processCollectionDone(s, start.OperationID)
		close(child.completed)
		awaitProcessCollectionDone(t, done)
		body, err := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: start.OperationID, BuildId: journal.scope.Host.BuildID, RuntimeId: journal.scope.Host.RuntimeID})
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{Body: body})
		if err != nil || out.Status != "ok" || strings.Contains(string(out.Data), "FAKE_SECRET") || !strings.Contains(string(out.Data), "[REDACTED]") {
			t.Fatal("credential escaped audit transport", err)
		}
	}
}

func processAuditInvoke(t *testing.T, s *computerConnector, operation string, body any) *desktop.Outcome {
	t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.ProcessAuditMethod().Handle(context.Background(), desktop.Request{OperationID: operation, Body: raw})
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	return out
}

// The audit method's exact replies: refusals, the not-observed fact, and the
// observed fact of each original publication with its own details. A second
// retained operation never lends its facts or excerpts to the first, and the
// command, stdout and stderr excerpts keep their places.
func TestProcessAuditHostMethodExactBytesPerOperation(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	s.AuditFilter = func(value string) (string, error) { return value, nil }
	child.stdoutData, child.stderrData = []byte("alpha-out"), []byte("alpha-err")
	start, err := s.startProcessWithAudit(context.Background(), connectorSlotHandle(t, s), "audit-a", "call", child.selectLaunch, processsvc.ProjectAuditCommand("git status", s.AuditFilter))
	if err != nil || start == nil {
		t.Fatal("process did not start", err)
	}
	child.terminal = true
	done := processCollectionDone(s, "audit-a")
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	// A second retained original: the first's published result under another
	// operation ID with its own output and command.
	s.mutations().fixture().Gate().Lock()
	first := s.mutations().fixture().Records()["audit-a"].Process
	result := processsvc.Inspect(first).Result.Clone()
	result.Intent.OperationID = "audit-b"
	result.Observation.Stdout, result.Observation.Stderr = []byte("beta-out"), []byte("beta-err")
	result.Observation.StdoutNext, result.Observation.StdoutBytes = 8, 8
	result.Observation.StderrNext, result.Observation.StderrBytes = 8, 8
	code := 3
	result.Observation.ExitCode = &code
	s.mutations().fixture().Put("audit-b", &settingsMutationOperation{ConnectorScope: true, Settled: true, Process: processsvc.Fixture{
		Origin: processsvc.Inspect(first).Origin, Result: &result, Publication: strings.Repeat("b", 64), CollectionDone: processsvc.Inspect(first).CollectionDone,
		AuditCommand: processsvc.ProjectAuditCommand("ls -la", s.AuditFilter)}.Attempt()})
	s.mutations().fixture().Gate().Unlock()
	build, runtime := journal.scope.Host.BuildID, journal.scope.Host.RuntimeID
	fact := func(id, exit, command, stdout, stderr string) string {
		return `{"state":"observed","fact":{"operationId":"` + id + `","buildId":"` + build + `","runtimeId":"` + runtime + `","exitCode":` + exit +
			`,"exitSignal":0,"rootWaited":true,"outputDrained":true,"groupCleanup":"confirmed","descendantCleanup":"confirmed","timedOut":false,"authorityLost":false,` +
			`"auditDetails":{"command":{"state":"filtered","text":"` + command + `"},"stdout":{"state":"filtered","text":"` + stdout + `"},"stderr":{"state":"filtered","text":"` + stderr + `"}}}}`
	}
	for _, tc := range []struct {
		name, operation string
		body            any
		want            desktop.Outcome
	}{
		{"effect", "audit-op", wire.ComputerProcessAuditRequest{OperationId: "audit-a", BuildId: build, RuntimeId: runtime}, desktop.Outcome{Status: "refused", Code: "invalid_ingress_request"}},
		{"malformed", "", []byte(`{"operationId":"audit-a"}`), desktop.Outcome{Status: "refused", Code: "invalid_ingress_request"}},
		{"not-observed", "", wire.ComputerProcessAuditRequest{OperationId: "absent", BuildId: build, RuntimeId: runtime}, desktop.Outcome{Status: "ok", Data: []byte(`{"state":"not_observed"}`)}},
		{"first", "", wire.ComputerProcessAuditRequest{OperationId: "audit-a", BuildId: build, RuntimeId: runtime}, desktop.Outcome{Status: "ok", Data: []byte(fact("audit-a", "7", "git status", "alpha-out", "alpha-err"))}},
		{"second", "", wire.ComputerProcessAuditRequest{OperationId: "audit-b", BuildId: build, RuntimeId: runtime}, desktop.Outcome{Status: "ok", Data: []byte(fact("audit-b", "3", "ls -la", "beta-out", "beta-err"))}},
		{"first-again", "", wire.ComputerProcessAuditRequest{OperationId: "audit-a", BuildId: build, RuntimeId: runtime}, desktop.Outcome{Status: "ok", Data: []byte(fact("audit-a", "7", "git status", "alpha-out", "alpha-err"))}},
	} {
		out := processAuditInvoke(t, s, tc.operation, tc.body)
		if out.Status != tc.want.Status || out.Code != tc.want.Code || out.RefusalReason != "" || out.NativeRefusalReason != "" || string(out.Data) != string(tc.want.Data) {
			t.Fatalf("%s: %s %s %s, want %s", tc.name, out.Status, out.Code, out.Data, tc.want.Data)
		}
	}
	if child.spawns != 1 || publisher.publishes != 1 {
		t.Fatal("audit repeated an effect", child.spawns, publisher.publishes)
	}
}

// Without a filter the observed fact keeps its terminal facts and reports
// every excerpt unavailable, in exact bytes.
func TestProcessAuditHostMethodExactBytesWithoutFilter(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	s.AuditFilter = nil
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	build, runtime := journal.scope.Host.BuildID, journal.scope.Host.RuntimeID
	out := processAuditInvoke(t, s, "", wire.ComputerProcessAuditRequest{OperationId: start.OperationID, BuildId: build, RuntimeId: runtime})
	want := `{"state":"observed","fact":{"operationId":"` + start.OperationID + `","buildId":"` + build + `","runtimeId":"` + runtime + `","exitCode":7,` +
		`"exitSignal":0,"rootWaited":true,"outputDrained":true,"groupCleanup":"confirmed","descendantCleanup":"confirmed","timedOut":false,"authorityLost":false,` +
		`"auditDetails":{"command":{"state":"unavailable","reason":"filter_unavailable"},"stdout":{"state":"unavailable","reason":"filter_unavailable"},"stderr":{"state":"unavailable","reason":"filter_unavailable"}}}}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want {
		t.Fatalf("%s %s %s", out.Status, out.Code, out.Data)
	}
}
