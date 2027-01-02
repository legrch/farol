package audit

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

type finish struct {
	Metadata struct {
		Source            string
		Kind              string
		RequestID         *string
		ReadDiagnostic    json.RawMessage
		DiagnosticBinding *string
	}
	Execution  json.RawMessage
	Stated     json.RawMessage
	Reason     *string
	DurationMs int64
	Rows       []json.RawMessage
	Unmapped   int
}

// fixture reads one file of what the desktop's own rules answered before they
// moved here.
func fixture(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil || json.Unmarshal(raw, out) != nil {
		t.Fatal(name, err)
	}
}

// eventOf is the event a sender hands in for one recorded row, with stated as
// its statement and the references it asked for.
func eventOf(t *testing.T, recorded finish, row Entry, observed bool) []byte {
	t.Helper()
	target := row.Target
	target.Workspace, target.WorkspaceIdentity = nil, nil
	event := map[string]any{
		"at":         row.At,
		"durationMs": *row.DurationMs,
		"source":     row.Source,
		"kind":       row.Kind,
		"target":     target,
		"stated":     map[string]any{"outcome": "pending", "code": nil},
	}
	if row.Lifecycle != nil {
		event["lifecycle"] = row.Lifecycle
	}
	if recorded.Metadata.RequestID != nil {
		event["requestId"] = recorded.Metadata.RequestID
	}
	if observed {
		event["stated"] = recorded.Stated
		if recorded.Metadata.ReadDiagnostic != nil {
			event["readDiagnostic"], event["diagnosticBinding"] = recorded.Metadata.ReadDiagnostic, recorded.Metadata.DiagnosticBinding
		}
		if recorded.Reason != nil {
			event["reason"] = recorded.Reason
		}
	}
	if row.Execution != nil {
		var references map[string]any
		if json.Unmarshal(recorded.Execution, &references) != nil {
			t.Fatal(string(recorded.Execution))
		}
		references["requestedAt"] = row.Timing.RequestedAt
		event["execution"] = references
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAnEventBecomesTheRowTheDesktopBuilt(t *testing.T) {
	var recorded []finish
	fixture(t, "desktop-finishes.json", &recorded)
	seen := map[string]bool{}
	for n, each := range recorded {
		unmappedCodes := 0
		for place, raw := range each.Rows {
			var row Entry
			if json.Unmarshal(raw, &row) != nil {
				t.Fatal(string(raw))
			}
			// What the log stored of the desktop's row, which names no workspace.
			stored, fits := Recorded(raw, nil, nil)
			want := string(fields.Marshal(stored))
			if !fits {
				t.Fatal(n, string(raw))
			}
			observed := row.Lifecycle == nil || place == 1
			got, ok := Observed(eventOf(t, each, row, observed), nil, nil, row.ID)
			if line := string(fields.Marshal(got.Row)); !ok || line != want {
				t.Fatalf("%d/%d %v\n%s\n%s", n, place, ok, line, want)
			}
			if got.Kind != row.Kind || got.Uncertain != (row.Outcome == verdict.Unknown || row.Outcome == verdict.Pending) {
				t.Fatal(n, got.Kind, got.Uncertain)
			}
			if got.Unmapped {
				unmappedCodes++
			}
			seen[row.Outcome] = true
			if row.Execution != nil && row.NativeRefusalReason != nil {
				seen["native"] = true
			}
			if row.ReadDiagnostic != nil {
				seen["diagnostic"] = true
			}
		}
		if unmappedCodes != each.Unmapped {
			t.Fatal(n, "unmapped", unmappedCodes, each.Unmapped)
		}
	}
	for _, shape := range []string{verdict.Done, verdict.Refused, verdict.Failed, verdict.Unknown, verdict.Pending, "native", "diagnostic"} {
		if !seen[shape] {
			t.Error("the fixture holds no", shape)
		}
	}
}

func TestAnEventSaysOneThingInAClosedShape(t *testing.T) {
	const head = `{"at":1,"durationMs":1,"source":"You","kind":"general.update","target":{}`
	ok := head + `,"stated":{"outcome":"done","code":null}}`
	id := "00000000-0000-4000-8000-000000000001"
	if got, fits := Observed([]byte(ok), nil, nil, id); !fits || got.Row.ID != id || got.Row.Outcome != verdict.Done {
		t.Fatal(got, fits)
	}
	for _, event := range []string{
		``, `[]`, head + `}`,
		head + `,"stated":{"outcome":"done","code":null},"thrown":true}`,
		head + `,"stated":{"outcome":"done","code":null},"outcome":"done"}`,
		head + `,"stated":{"outcome":"finished","code":null}}`,
		head + `,"stated":{"outcome":"done","code":7}}`,
		head + `,"stated":{"outcome":"done"}}`,
		head + `,"thrown":false}`,
		head + `,"answered":{}}`,
		head + `,"answered":{"value":{},"rejected":"yes"}}`,
		head + `,"stated":{"outcome":"done","code":null},"execution":{"operationRef":null}}`,
		`{"at":1,"durationMs":1,"source":"You","kind":"general.update","target":{"workspace":"Named"},"stated":{"outcome":"done","code":null}}`,
	} {
		got, fits := Observed([]byte(event), nil, nil, id)
		if fits {
			t.Error("taken", event, got)
		}
	}
	// A refused event is still counted as what it may have been.
	got, fits := Observed([]byte(head+`,"thrown":true,"extra":1}`), nil, nil, id)
	if fits || got.Kind != "general.update" || !got.Uncertain {
		t.Fatal(got, fits)
	}
	if got, _ := Observed([]byte(`{"kind":"nonsense"}`), nil, nil, id); got.Kind != unparsedKind || !got.Uncertain {
		t.Fatal(got)
	}
	counted := Unfit(got)
	if counted.RejectedMetadata != 1 || counted.DroppedEntries != 1 || counted.UnrecordedUncertainEntries != 1 ||
		counted.RecentRejections[0].Kind != "general.update" || counted.Empty() || !(Counters{}).Empty() {
		t.Fatalf("%+v", counted)
	}
}

func TestARowOfTheEnginesOwnIsItsEvent(t *testing.T) {
	at := time.UnixMilli(1_790_000_000_000)
	lifecycle := &Lifecycle{
		ID:    "l",
		Phase: "started",
	}
	for name, c := range map[string]struct {
		own      Own
		duration int64
		code     string
	}{
		"rounded": {Own{
			Source:    "You",
			Kind:      "connection.start",
			Outcome:   verdict.OutcomePending,
			Took:      1500 * time.Microsecond,
			Lifecycle: lifecycle,
		}, 2, ""},
		"never less": {Own{
			Outcome: "done",
			Took:    -time.Second,
		}, 0, ""},
		"a code": {Own{
			Outcome: "refused",
			Code:    "C",
		}, 0, "C"},
	} {
		got := c.own.Event(at)
		code := ""
		if got.Stated.Code != nil {
			code = *got.Stated.Code
		}
		if got.At != at.UnixMilli() || got.DurationMs != c.duration || got.Source != c.own.Source || got.Kind != c.own.Kind ||
			got.Stated.Outcome != c.own.Outcome || code != c.code || got.Lifecycle != c.own.Lifecycle {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestARefusedProofIsOneRowOfCodex(t *testing.T) {
	at := time.UnixMilli(1_792_670_400_000)
	for _, row := range []struct {
		proof   string
		code    string
		outcome string
	}{
		{"base", "CODEX_HOST_COMPACTION_UNAVAILABLE", "refused"},
		{"handoff", "CODEX_HOST_TASK_SOURCE_UNCONFIRMED", "unknown"},
		{"followup", "CODEX_HOST_FOLLOWUP_UNAVAILABLE", "refused"},
		{"message", "CODEX_HOST_MESSAGE_UNAVAILABLE", "refused"},
		{"interrupt", "CODEX_HOST_INTERRUPT_UNAVAILABLE", "refused"},
	} {
		observation, ok := Observed(fields.Marshal(CodexRefusal(row.proof, row.code, 1500*time.Millisecond).Event(at)), nil, nil, "00000000-0000-4000-8000-000000000001")
		got := observation.Row
		// A code or a kind that the inventory lacks would be written as another one.
		if !ok || got.Source != "Codex" || got.Kind != "host.codex-"+row.proof+"-schema" || got.Outcome != row.outcome || got.Code == nil || *got.Code != row.code ||
			got.DurationMs == nil || *got.DurationMs != 1500 || got.At != at.UnixMilli() || got.Lifecycle != nil {
			t.Errorf("%s: %+v", row.proof, got)
		}
	}
}
