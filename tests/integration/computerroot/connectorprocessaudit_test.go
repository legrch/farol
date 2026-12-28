package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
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

func TestProcessEndDoesNotDiscloseRawOutput(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	s.AuditFilter = nil // Explicitly exercise the unavailable-filter path.
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	end := processEndBytes(t, s, start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
	if strings.Contains(string(end), `"text":"saved"`) || strings.Contains(string(end), `"text":"err"`) {
		t.Fatal("process end disclosed raw output")
	}
	var fact wire.ComputerProcessTerminalAudit
	if json.Unmarshal(end, &fact) != nil || fact.OperationId != start.OperationID || fact.AuditDetails == nil || fact.AuditDetails.Stdout.State != "unavailable" {
		t.Fatal("missing original process end")
	}
	if processEndBytes(t, s, start.OperationID, journal.scope.Host.BuildID, "other") != nil {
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

func TestProcessEndNeverCarriesRawProcessSecrets(t *testing.T) {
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
		if end := processEndBytes(t, s, start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID); end == nil || strings.Contains(string(end), "PRIVATE-") {
			t.Fatal("process end exposed source material")
		}
	}
}

func TestProductionProcessEndMasksLibraryCredential(t *testing.T) {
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
	end := processEndBytes(t, s, start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
	var fact wire.ComputerProcessTerminalAudit
	if json.Unmarshal(end, &fact) != nil || fact.AuditDetails == nil {
		t.Fatal("original process end unavailable")
	}
	if strings.Contains(string(end), secret) || fact.AuditDetails.Stdout.Text == nil || *fact.AuditDetails.Stdout.Text != "[REDACTED]" || fact.AuditDetails.Stderr.Text == nil || *fact.AuditDetails.Stderr.Text != string(child.stderrData) {
		t.Fatal("production audit did not protect the secret and retain the diagnostic")
	}
}

// A process end may only carry already filtered command and output.
func TestProcessEndMasksCredentialArguments(t *testing.T) {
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
		end := processEndBytes(t, s, start.OperationID, journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
		if strings.Contains(string(end), "FAKE_SECRET") || !strings.Contains(string(end), "[REDACTED]") {
			t.Fatal("credential escaped the process end")
		}
	}
}

// processEndBytes is the encoded end of one process as the operations log
// receives it, in the closed shape of the wire, nil where none was observed. It holds to the closed shape.
func processEndBytes(t *testing.T, s *computerConnector, operation, build, runtime string) []byte {
	t.Helper()
	end, observed := s.Commands().ProcessEnd(context.Background(), audit.Reference{OperationID: operation, BuildID: build, RuntimeID: runtime})
	if !observed {
		return nil
	}
	if end.Damaged || end.Details == nil {
		t.Fatal("process end without its details", end)
	}
	excerpt := func(value audit.Excerpt) wire.ComputerProcessAuditExcerpt {
		return wire.ComputerProcessAuditExcerpt{State: value.State, Reason: value.Reason, Text: value.Text}
	}
	data, err := json.Marshal(wire.ComputerProcessTerminalAudit{OperationId: end.OperationID, BuildId: end.BuildID, RuntimeId: end.RuntimeID, ExitCode: end.ExitCode, ExitSignal: end.ExitSignal,
		RootWaited: end.Facts.RootWaited, OutputDrained: end.Facts.OutputDrained, GroupCleanup: end.Facts.GroupCleanup, DescendantCleanup: end.Facts.DescendantCleanup,
		TimedOut: end.Facts.TimedOut, AuthorityLost: end.Facts.AuthorityLost,
		AuditDetails: &wire.ComputerProcessAuditDetails{Command: excerpt(end.Details.Command), Stdout: excerpt(end.Details.Stdout), Stderr: excerpt(end.Details.Stderr)}})
	if err != nil || wire.Validate("ComputerProcessTerminalAudit", data) != nil {
		t.Fatal("process end outside its shape", err)
	}
	return data
}

// The exact ends of processes: nothing for one that was not observed, and the
// fact of each original publication with its own details. A second
// retained operation never lends its facts or excerpts to the first, and the
// command, stdout and stderr excerpts keep their places.
func TestProcessEndExactBytesPerOperation(t *testing.T) {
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
		return `{"operationId":"` + id + `","buildId":"` + build + `","runtimeId":"` + runtime + `","exitCode":` + exit +
			`,"exitSignal":0,"rootWaited":true,"outputDrained":true,"groupCleanup":"confirmed","descendantCleanup":"confirmed","timedOut":false,"authorityLost":false,` +
			`"auditDetails":{"command":{"state":"filtered","text":"` + command + `"},"stdout":{"state":"filtered","text":"` + stdout + `"},"stderr":{"state":"filtered","text":"` + stderr + `"}}}`
	}
	for _, tc := range []struct{ name, operation, want string }{
		{"not-observed", "absent", ""},
		{"first", "audit-a", fact("audit-a", "7", "git status", "alpha-out", "alpha-err")},
		{"second", "audit-b", fact("audit-b", "3", "ls -la", "beta-out", "beta-err")},
		{"first-again", "audit-a", fact("audit-a", "7", "git status", "alpha-out", "alpha-err")},
	} {
		if got := string(processEndBytes(t, s, tc.operation, build, runtime)); got != tc.want {
			t.Fatalf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	if child.spawns != 1 || publisher.publishes != 1 {
		t.Fatal("audit repeated an effect", child.spawns, publisher.publishes)
	}
}

// Without a filter the observed fact keeps its terminal facts and reports
// every excerpt unavailable, in exact bytes.
func TestProcessEndExactBytesWithoutFilter(t *testing.T) {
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
	want := `{"operationId":"` + start.OperationID + `","buildId":"` + build + `","runtimeId":"` + runtime + `","exitCode":7,` +
		`"exitSignal":0,"rootWaited":true,"outputDrained":true,"groupCleanup":"confirmed","descendantCleanup":"confirmed","timedOut":false,"authorityLost":false,` +
		`"auditDetails":{"command":{"state":"unavailable","reason":"filter_unavailable"},"stdout":{"state":"unavailable","reason":"filter_unavailable"},"stderr":{"state":"unavailable","reason":"filter_unavailable"}}}`
	if got := string(processEndBytes(t, s, start.OperationID, build, runtime)); got != want {
		t.Fatal(got)
	}
}
