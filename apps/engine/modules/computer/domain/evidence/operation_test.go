package evidence

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// An entry gives only the members the report names: what the log keeps beside
// them, or learns to keep, does not leave by itself.
func TestEntryIsAnAllowlist(t *testing.T) {
	text := func(s string) *string { return &s }
	full := audit.Entry{
		ID:                "id",
		At:                1,
		Source:            "ChatGPT",
		Kind:              "computer_shell_start",
		Outcome:           "unknown",
		RequestID:         text("REQUEST-CANARY"),
		DiagnosticBinding: text("BINDING-CANARY"),
		ReadDiagnostic: &audit.Diagnostic{
			Stage:  "STAGE-CANARY",
			Reason: "REASON-CANARY",
		},
		Target: audit.Target{Command: text("other")},
		Execution: &audit.Execution{Schema: "farol.operation/2",
			OperationRef: &audit.Reference{
				Owner:             "computer.process",
				OperationID:       "op",
				BuildID:           "build",
				RuntimeID:         "runtime",
				Binding:           "accepted",
				BackendGeneration: text("GENERATION-CANARY"),
			},
			ExecutionFacts: &audit.Facts{
				GroupCleanup:      "confirmed",
				DescendantCleanup: "unverified",
			},
			AuditDetails: &audit.Details{Command: audit.Excerpt{
				State: "filtered",
				Text:  text("COMMAND-CANARY"),
			},
				Stdout: audit.Excerpt{
					State: "filtered",
					Text:  text("OUTPUT-CANARY"),
				}}},
	}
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
		if got := operations.value(0).List("activeLifecycleIds"); len(got) != 0 {
			t.Fatal(name, got)
		}
	}
	complete := Operations{Active: []string{"running"}}.value(0)
	if got := complete.List("activeLifecycleIds"); len(got) != 1 || got[0] != "running" || complete.Get("readIncomplete") != nil {
		t.Fatal(got)
	}
}

// An operation whose end is among the entries is over, though the desktop named
// it before that end was written.
func TestAnEndedOperationIsNotUnderWay(t *testing.T) {
	step := func(id, phase string) audit.Entry {
		return audit.Entry{Lifecycle: &audit.Lifecycle{
			ID:    id,
			Phase: phase,
		}}
	}
	got := Operations{Entries: []audit.Entry{step("running", "started"), step("ended", "observed"), {}},
		Active: []string{"running", "ended", "unwritten"}}.value(0).List("activeLifecycleIds")
	if len(got) != 2 || got[0] != "running" || got[1] != "unwritten" {
		t.Fatal(got)
	}
}

// A stored line is read by a closed schema. The path inside a workspace is the
// one text of the owner's that the report carries.
func TestNothingPlantedInAStoredLineLeaves(t *testing.T) {
	in := input(t, "verified")
	if in.Log == nil || len(in.Log.Lines) == 0 {
		t.Fatal("no lines")
	}
	settings, err := document.Read(in.Settings)
	if err != nil {
		t.Fatal(err)
	}
	labels := Settings{Document: settings}.Labels()
	stored := 0
	for _, line := range in.Log.Lines {
		var shape any
		if err := json.Unmarshal(line, &shape); err != nil {
			t.Fatal(err)
		}
		for _, spot := range spots(shape, nil) {
			var mutated any
			if err := json.Unmarshal(line, &mutated); err != nil {
				t.Fatal(err)
			}
			set(mutated, spot, canary)
			raw, err := json.Marshal(mutated)
			if err != nil {
				t.Fatal(err)
			}
			entry, ok := audit.Stored(raw, labels)
			if !ok {
				continue
			}
			stored++
			for _, leak := range reported(t, &Operations{Entries: []audit.Entry{entry}}, Settings{}) {
				if leak != ".operations.entries[].target.relativePath" {
					t.Error(spot, leak)
				}
			}
		}
	}
	if stored == 0 {
		t.Fatal("no planted line was read")
	}
}

// The counts of what was not recorded are read back from files. Only words of
// Farol's own schema leave them, however a planted value is shaped.
func TestOnlyTheSchemasWordsLeaveTheCounts(t *testing.T) {
	rejected := func(kind string, issues ...audit.Issue) Operations {
		return Operations{Counters: audit.Counters{RecentRejections: []audit.Rejection{{Kind: kind, Issues: issues}}}}
	}
	other := audit.Rejection{
		Kind:   "unrecognized",
		Issues: []audit.Issue{{Path: "unrecognized", Code: "unrecognized"}},
	}
	for _, planted := range []string{canary, "sk-live-abc123", "192.168.1.20", "mail.example.com", "ghp_abc123",
		"target.sk-live-abc123", "target.ghp_abc123…", "custom.host", ""} {
		operations := rejected(planted, audit.Issue{
			Path: planted,
			Code: planted,
		})
		if got := operations.Closed().Counters.RecentRejections; !reflect.DeepEqual(got, []audit.Rejection{other}) {
			t.Error(planted, got)
		}
		if got := operations.Counters.RecentRejections[0].Kind; got != planted {
			t.Error("changed what it was given", got)
		}
	}
	known := []audit.Issue{{Path: "(root)", Code: "custom"}, {Path: "target.relativePath", Code: "invalid_type"},
		{Path: "operationRef.operationId", Code: "invalid_format"}, {Path: "target.#.?", Code: "too_big"},
		{Path: "executionFacts.groupCleanup…", Code: "invalid_value"}}
	for _, kind := range []string{"general.update", "unparsed"} {
		got := rejected(kind, known...).Closed().Counters.RecentRejections
		if !reflect.DeepEqual(got, rejected(kind, known...).Counters.RecentRejections) {
			t.Error(kind, got)
		}
	}
}
