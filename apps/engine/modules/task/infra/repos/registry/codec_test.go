package registry

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// furthest is the last time a JavaScript Date holds, in milliseconds.
const furthest = 8_640_000_000_000_000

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
	data, err := encode(widest(), time.UnixMilli(furthest))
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
		"after dates": {registry.Stored{}, time.UnixMilli(furthest + 1), registry.ErrValue},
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

// The codec reads and writes an Agent that owes a result as it stands: only the
// domain's restore settles it, so that an open sees the change and saves it.
func TestTheCodecDoesNotSettleAnOwingAgent(t *testing.T) {
	task := registry.Task{ID: "a", SessionID: "a", TurnID: "a", Label: "a", Lifecycle: registry.Running}
	task.Agent = registry.AgentSummary{
		Presence: registry.Reported, Phase: registry.AgentCompleted, WorkspaceID: "w", ResultAvailable: true,
		Delivery: registry.DeliveryPending, Enforcement: registry.EnforcementVerified,
	}
	data, err := encode(registry.Stored{Revision: 2, Tasks: []registry.Task{task}}, time.UnixMilli(0))
	if err != nil {
		t.Fatal(err)
	}
	back, err := decode(data)
	if err != nil || back.Revision != 2 || back.Tasks[0] != task {
		t.Fatal(err, back)
	}
}

// How the reader takes what JavaScript and encoding/json could take otherwise:
// each case differs from an accepted file in one place.
func TestDecodeReadsAsJavaScriptDoes(t *testing.T) {
	task := registry.Task{ID: "a", SessionID: "a", TurnID: "a", Label: "a", Lifecycle: registry.Idle}
	data, err := encode(registry.Stored{Tasks: []registry.Task{task}}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	alter := func(old, new string) []byte {
		t.Helper()
		altered := bytes.Replace(data, []byte(old), []byte(new), 1)
		if bytes.Equal(altered, data) {
			t.Fatal("no such text", old)
		}
		return altered
	}
	for name, c := range map[string]struct {
		data  []byte
		label string
	}{
		"the last of two members": {alter(`"label": "a"`, `"label": 1, "label": "b"`), "b"},
		"an underflow is zero":    {alter(`"revision": 0`, `"revision": 1e-999`), "a"},
		"minus zero is zero":      {alter(`"revision": 0`, `"revision": -0`), "a"},
		"a lone surrogate stays":  {alter(`"label": "a"`, `"label": "\ud800"`), "\xed\xa0\x80"},
		"bytes that are not text": {alter(`"label": "a"`, "\"label\": \"\xff\""), "\ufffd"},
	} {
		state, err := decode(c.data)
		if err != nil || state.Revision != 0 || len(state.Tasks) != 1 || state.Tasks[0].Label != c.label {
			t.Error(name, state, err)
		}
	}
	for name, refused := range map[string][]byte{
		"the last of two members":    alter(`"label": "a"`, `"label": "b", "label": 1`),
		"a member named as an index": alter(`"label": "a"`, `"0": 1, "label": "a"`),
		"above every number":         alter(`"revision": 0`, `"revision": 1e999`),
		"below every number":         alter(`"revision": 0`, `"revision": -1e999`),
		"no document":                nil,
		"text after the document":    append(bytes.Clone(data), "{}"...),
	} {
		if state, err := decode(refused); !errors.Is(err, repo.ErrRegistryCorrupt) || state.Tasks != nil {
			t.Error(name, err)
		}
	}
}
