package evidence

import (
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// An entry gives only the members the report names: what the log keeps beside
// them, or learns to keep, does not leave by itself.
func TestEntryIsAnAllowlist(t *testing.T) {
	text := func(s string) *string { return &s }
	full := audit.Entry{ID: "id", At: 1, Source: "ChatGPT", Kind: "computer_shell_start", Outcome: "unknown",
		RequestID: text("REQUEST-CANARY"), DiagnosticBinding: text("BINDING-CANARY"),
		ReadDiagnostic: &audit.Diagnostic{Stage: "STAGE-CANARY", Reason: "REASON-CANARY"},
		Target:         audit.Target{Command: text("other")},
		Execution: &audit.Execution{Schema: "farol.operation/2",
			OperationRef: &audit.Reference{Owner: "computer.process", OperationID: "op", BuildID: "build", RuntimeID: "runtime",
				Binding: "accepted", BackendGeneration: text("GENERATION-CANARY")},
			ExecutionFacts: &audit.Facts{GroupCleanup: "confirmed", DescendantCleanup: "unverified"},
			AuditDetails: &audit.Details{Command: audit.Excerpt{State: "filtered", Text: text("COMMAND-CANARY")},
				Stdout: audit.Excerpt{State: "filtered", Text: text("OUTPUT-CANARY")}}}}
	got := string(document.Compact(entry(full)))
	if strings.Contains(got, "CANARY") {
		t.Fatal(got)
	}
	want := `{"id":"id","at":1,"source":"ChatGPT","kind":"computer_shell_start","target":{"command":"other"},"outcome":"unknown",` +
		`"code":null,"durationMs":null,"schema":"farol.operation/2","operationRef":{"owner":"computer.process","operationId":"op",` +
		`"buildId":"build","runtimeId":"runtime","binding":"accepted"},"subjectRef":null,"timing":null,"exit":null,` +
		`"executionFacts":{"rootWaited":false,"outputDrained":false,"groupCleanup":"confirmed","descendantCleanup":"unverified",` +
		`"timedOut":false,"authorityLost":false}}`
	if got != want {
		t.Fatal(got)
	}
}

func TestActiveOperationsNeedACompleteRead(t *testing.T) {
	for name, operations := range map[string]Operations{
		"incomplete":   {Incomplete: true},
		"corrupt":      {Corrupt: 1},
		"write failed": {Counters: audit.Counters{WriteFailures: 1}},
		"dropped":      {Counters: audit.Counters{DroppedEntries: 1}},
	} {
		operations.Active = []string{"running"}
		if got := operations.value().List("activeLifecycleIds"); len(got) != 0 {
			t.Fatal(name, got)
		}
	}
	complete := Operations{Active: []string{"running"}}.value()
	if got := complete.List("activeLifecycleIds"); len(got) != 1 || got[0] != "running" || complete.Get("readIncomplete") != nil {
		t.Fatal(got)
	}
}

// An operation whose end is among the entries is over, though the desktop named
// it before that end was written.
func TestAnEndedOperationIsNotUnderWay(t *testing.T) {
	step := func(id, phase string) audit.Entry {
		return audit.Entry{Lifecycle: &audit.Lifecycle{ID: id, Phase: phase}}
	}
	got := Operations{Entries: []audit.Entry{step("running", "started"), step("ended", "observed"), {}},
		Active: []string{"running", "ended", "unwritten"}}.value().List("activeLifecycleIds")
	if len(got) != 2 || got[0] != "running" || got[1] != "unwritten" {
		t.Fatal(got)
	}
}
