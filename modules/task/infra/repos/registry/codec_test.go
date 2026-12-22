package registry

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

// widest is the largest state the domain can hold: every text at its limit, in
// the characters that cost the most bytes in the file, and every word the
// longest of its kind.
func widest() registry.Stored {
	// A lone surrogate and a control character are both six bytes written.
	text := func(n int) string { return strings.Repeat("\xed\xa0\x80", n) }
	state := registry.Stored{Revision: maxInteger}
	for i := range registry.Capacity {
		// Identifiers must differ, and a control character written as an escape
		// costs as much as a surrogate.
		id := text(119) + string(rune(1+i))
		state.Tasks = append(state.Tasks, registry.Task{
			ID: id, SessionID: id, TurnID: id, Label: text(80),
			RequestedModel: text(120), ObservedModel: text(120), RequestedMode: text(120), ObservedMode: text(120),
			Lifecycle: registry.Unknown,
			Agent: registry.AgentSummary{
				Presence: registry.Reported, Binding: strings.Repeat("f", 64), Phase: registry.AgentUnknown,
				WorkspaceID: text(120), Delivery: registry.DeliveryNone, Enforcement: registry.EnforcementNone,
				Observation: registry.ObservationUnavailable,
			},
			Context: registry.ContextSummary{
				Presence: registry.Reported, Epoch: maxInteger, Phase: registry.ContextConfirmed,
				Source: registry.SourceHistory, Code: text(160),
			},
			// The shortest scheme leaves every other code point of the address free.
			ConversationURL: "a:" + text(2046),
		})
	}
	return state
}

// The domain's limits keep every legal state under the bound of the readers, so
// a save has no size to refuse.
func TestTheLargestLegalStateIsUnderTheReadBound(t *testing.T) {
	// The last time a Date holds has a sign and a year of six digits, which is
	// the longest spelling.
	data, err := encode(widest(), time.UnixMilli(stampRange))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 101_853 || len(data) >= maxBytes {
		t.Fatalf("%d bytes of %d", len(data), maxBytes)
	}
	back, err := decode(data)
	if err != nil || len(back.Tasks) != registry.Capacity || back.Tasks[4] != widest().Tasks[4] {
		t.Fatal(err)
	}
}

func TestEncodeRefusesWhatTheFileCannotHold(t *testing.T) {
	task := registry.Task{ID: "a", SessionID: "a", TurnID: "a", Label: "a", Lifecycle: registry.Idle}
	long := task
	long.Label = strings.Repeat("a", 81)
	broken := task
	broken.ID = "\xff"
	for name, c := range map[string]struct {
		state registry.Stored
		at    time.Time
		want  error
	}{
		"revision":    {registry.Stored{Revision: maxInteger + 1}, time.Now(), registry.ErrRevision},
		"capacity":    {registry.Stored{Tasks: []registry.Task{task, task, task, task, task, task}}, time.Now(), registry.ErrCapacity},
		"label":       {registry.Stored{Tasks: []registry.Task{long}}, time.Now(), registry.ErrValue},
		"not text":    {registry.Stored{Tasks: []registry.Task{broken}}, time.Now(), registry.ErrValue},
		"after dates": {registry.Stored{}, time.UnixMilli(stampRange + 1), registry.ErrValue},
	} {
		if data, err := encode(c.state, c.at); data != nil || !errors.Is(err, c.want) {
			t.Error(name, err)
		}
	}
}

// The state is written as the file holds it: a running turn stays running, the
// caller's slice stays as it was.
func TestEncodeNormalizesACopy(t *testing.T) {
	state := registry.Stored{Tasks: []registry.Task{{ID: " a ", SessionID: "a", TurnID: "a", Label: " a ", Lifecycle: registry.Running}}}
	data, err := encode(state, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"taskId": " a "`, `"label": "a"`, `"lifecycle": "running"`, `"revision": 0`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Error(want, string(data))
		}
	}
	if state.Tasks[0].Label != " a " {
		t.Fatal("the input changed")
	}
}

// What the corpus does not hold: each of these differs from an accepted file in
// one value only.
func TestDecodeRefusesWhatTheSchemaRefuses(t *testing.T) {
	task := registry.Task{ID: "a", SessionID: "a", TurnID: "a", Label: "a", Lifecycle: registry.Idle}
	task.Agent = registry.AgentSummary{
		Presence: registry.Reported, Phase: registry.AgentRunning, WorkspaceID: "w",
		Delivery: registry.DeliveryNone, Enforcement: registry.EnforcementNone,
	}
	task.Context = registry.ContextSummary{Presence: registry.Reported, Epoch: 1, Phase: registry.ContextActive}
	data, err := encode(registry.Stored{Tasks: []registry.Task{task}}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(data); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		// A present empty string is not the none the domain reads it as.
		{`"requestedModel": null`, `"requestedModel": ""`},
		{`"observedModel": null`, `"observedModel": ""`},
		{`"requestedMode": null`, `"requestedMode": ""`},
		{`"observedMode": null`, `"observedMode": ""`},
		{`"conversationUrl": null`, `"conversationUrl": ""`},
		{`"source": null`, `"source": ""`},
		{`"code": null`, `"code": ""`},
		{`"phase": "running",`, `"assignmentBindingSha256": "", "phase": "running",`},
		{`"resultAvailable": false`, `"resultAvailable": false, "observation": ""`},
		// Present null is not absent.
		{`"resultAvailable": false`, `"resultAvailable": false, "observation": null`},
		// Keys are matched exactly and none is ignored.
		{`"taskId"`, `"taskID"`},
		{`"epoch": 1`, `"Epoch": 1`},
		{`"label": "a",`, `"label": "a", "extra": 1,`},
		{`"provider": "chatgpt"`, `"provider": "Chatgpt"`},
		{`"provider": "chatgpt"`, `"provider": ["chatgpt"]`},
		{`"hasComputer": false`, `"hasComputer": "false"`},
		{`"epoch": 1`, `"epoch": 1.5`},
		{`"epoch": 1`, `"epoch": "1"`},
		{`"tasks": [`, `"tasks": {}, "was": [`},
	} {
		altered := bytes.Replace(data, []byte(change[0]), []byte(change[1]), 1)
		if bytes.Equal(altered, data) {
			t.Fatal("no such text", change[0])
		}
		if state, err := decode(altered); !errors.Is(err, repo.ErrRegistryCorrupt) || state.Tasks != nil {
			t.Error(change, err)
		}
	}
}

// The spellings are Date.prototype.toISOString's.
func TestTheStamp(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 9, 18, 19, 0, 0, 7_999_999, time.FixedZone("", 3*3600)), "2026-09-18T16:00:00.007Z"},
		{time.Unix(0, -1), "1969-12-31T23:59:59.999Z"},
		{time.Date(7, 1, 2, 3, 4, 5, 0, time.UTC), "0007-01-02T03:04:05.000Z"},
		{time.Date(10_000, 1, 1, 0, 0, 0, 0, time.UTC), "+010000-01-01T00:00:00.000Z"},
		{time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC), "-000001-01-01T00:00:00.000Z"},
		{time.UnixMilli(stampRange), "+275760-09-13T00:00:00.000Z"},
		{time.UnixMilli(-stampRange), "-271821-04-20T00:00:00.000Z"},
	} {
		got, ok := stamp(c.at)
		if !ok || got != c.want || !stamped(got) {
			t.Error(got, ok, c.want)
		}
	}
	for _, at := range []time.Time{time.UnixMilli(stampRange + 1), time.UnixMilli(-stampRange - 1)} {
		if got, ok := stamp(at); ok {
			t.Error(got)
		}
	}
	for _, value := range []string{
		"", "+", "2026", "-000000-01-01T00:00:00.000Z", "2026-09-18T16:00:00,000Z", "2026-09-18T6:00:00.000Z",
		"+275760-09-13T00:00:00.001Z", "2025-02-29T00:00:00.000Z",
	} {
		if stamped(value) {
			t.Error("accepted", value)
		}
	}
}
