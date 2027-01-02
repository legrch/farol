package conversation

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestRehydrateTakesOnlyTheUnsettledAdmissionOnce(t *testing.T) {
	for _, tc := range []struct {
		from   Lifecycle
		want   Lifecycle
		result turn.CancelResult
		id     string
		turn   string
	}{
		{Running, Cancelled, turn.CancelConfirmed, "task-1", "turn-1"},
		{TabCompleted, Unknown, turn.CancelUnknown, "task-1", "turn-1"},
		{TabCompleted, Cancelled, turn.CancelConfirmed, "task-1", "turn-1"},
		{Unknown, Unknown, turn.CancelConfirmed, "task-1", "turn-1"},
		{Cancelled, Cancelled, turn.CancelUnknown, "task-1", "turn-1"},
		{Idle, Idle, turn.CancelConfirmed, "task-1", "old"},
		{Idle, Idle, turn.CancelConfirmed, "missing", "turn-1"},
	} {
		task := owned(1)
		task.Lifecycle = tc.from
		got := ok(t)(Registry{}.Rehydrate(Stored{Tasks: []Tab{task}}, turn.Cancellation{
			TaskID: tc.id,
			TurnID: tc.turn,
			Result: tc.result,
		}))
		if got.Stored().Tasks[0].Lifecycle != tc.want {
			t.Fatal(tc, got.Stored())
		}
	}
}

func TestRehydratesAStoredStateOnce(t *testing.T) {
	stored := Stored{
		Revision: 9,
		Tasks:    []Tab{owned(1), owned(2)},
	}
	r := ok(t)(Registry{}.Rehydrate(stored))
	if r.Revision() != 9 || !slices.Equal(r.Stored().Tasks, stored.Tasks) {
		t.Fatalf("%d %+v", r.Revision(), r.Stored().Tasks)
	}
	refused(t, r, domain.ErrOccupied)(r.Rehydrate(Stored{
		Revision: 10,
		Tasks:    []Tab{owned(3)},
	}))
	// A registry that was used and emptied is not a new one.
	emptied := ok(t)(admit(t, Registry{}, 1).Close("task-1"))
	refused(t, emptied, domain.ErrOccupied)(emptied.Rehydrate(Stored{}))
}

func TestRehydratesAThreadsTaskWhoseIdentitiesAreEqual(t *testing.T) {
	thread := Tab{
		ID:        "thread-1",
		SessionID: "thread-1",
		TurnID:    "turn-1",
		Label:     "Codex task 1",
		Lifecycle: Idle,
	}
	r := ok(t)(Registry{}.Rehydrate(Stored{
		Revision: 3,
		Tasks:    []Tab{thread, owned(2)},
	}))
	if held(r, "thread-1") != thread {
		t.Fatalf("%+v", held(r, "thread-1"))
	}
}

func TestARunningTaskRehydratesAsUnknownInOneStep(t *testing.T) {
	stored := Stored{Revision: 4}
	for i, lifecycle := range []Lifecycle{Running, Running, TabCompleted, Idle, Cancelled} {
		task := owned(i + 1)
		task.Lifecycle = lifecycle
		task.Agent = summary(AgentFailed, DeliveryNone)
		stored.Tasks = append(stored.Tasks, task)
	}
	input := slices.Clone(stored.Tasks)
	r := ok(t)(Registry{}.Rehydrate(stored))
	want := slices.Clone(input)
	want[0].Lifecycle, want[1].Lifecycle = Unknown, Unknown
	if r.Revision() != 5 || !slices.Equal(r.Stored().Tasks, want) {
		t.Fatalf("%d %+v", r.Revision(), r.Stored().Tasks)
	}
	if !slices.Equal(stored.Tasks, input) {
		t.Fatal("rehydration changed its input")
	}
	stored.Tasks[2].Label = "changed"
	if !slices.Equal(r.Stored().Tasks, want) {
		t.Fatal("the registry shares the input")
	}
}

// No version runs an Agent any more, so one that owes a result is unknown. Every
// other summary, an absent or a cleared one too, is rehydrated as it was stored.
func TestAnOwingAgentRehydratesAsUnknown(t *testing.T) {
	var agents []AgentSummary
	for _, phase := range []AgentPhase{AgentRunning, AgentCompleted, AgentCancelled, AgentFailed, AgentUnknown} {
		for _, delivery := range []Delivery{DeliveryNone, DeliveryPending, DeliveryAcknowledged} {
			agent := summary(phase, delivery)
			agent.ResultAvailable, agent.Observation = true, ObservationCurrent
			agents = append(agents, agent)
		}
	}
	agents = append(agents, AgentSummary{}, AgentSummary{Presence: Cleared})
	settled := 0
	for _, agent := range agents {
		task := owned(1)
		task.Agent = agent
		r := ok(t)(Registry{}.Rehydrate(Stored{
			Revision: 4,
			Tasks:    []Tab{task},
		}))
		want, revision := task, uint64(4)
		if agent.Phase == AgentRunning || agent.Phase == AgentCompleted && agent.Delivery != DeliveryAcknowledged {
			settled, revision = settled+1, 5
			want.Agent = AgentSummary{
				Presence:    Reported,
				Binding:     agent.Binding,
				Phase:       AgentUnknown,
				WorkspaceID: agent.WorkspaceID,
				Delivery:    DeliveryNone,
				Enforcement: EnforcementNone,
			}
		}
		if got := held(r, "task-1"); got != want || r.Revision() != revision {
			t.Fatalf("%+v: %d %+v", agent, r.Revision(), got.Agent)
		}
		// What one open settled, the next one leaves.
		again := ok(t)(Registry{}.Rehydrate(r.Stored()))
		if held(again, "task-1") != want || again.Revision() != revision {
			t.Fatalf("%+v: %d %+v", agent, again.Revision(), held(again, "task-1").Agent)
		}
	}
	if settled != 5 {
		t.Fatal(settled)
	}
}

// The turns and the Agents settled together take one step.
func TestRunningTurnsAndOwingAgentsAreOneStep(t *testing.T) {
	running, owing, both := owned(1), owned(2), owned(3)
	running.Lifecycle, both.Lifecycle = Running, Running
	owing.Agent, both.Agent = summary(AgentRunning, DeliveryNone), summary(AgentCompleted, DeliveryPending)
	r := ok(t)(Registry{}.Rehydrate(Stored{
		Revision: 4,
		Tasks:    []Tab{running, owing, both},
	}))
	if r.Revision() != 5 {
		t.Fatal(r.Revision())
	}
	refused(t, Registry{}, domain.ErrRevision)(Registry{}.Rehydrate(Stored{
		Revision: maxInteger,
		Tasks:    []Tab{owing},
	}))
}

func TestRehydrateRefusesAllOfABadState(t *testing.T) {
	var r Registry
	bad := owned(2)
	bad.Label = ""
	twin := owned(2)
	twin.SessionID = "session-1"
	busy := owned(1)
	busy.Lifecycle = Running
	for _, c := range []struct {
		stored Stored
		want   error
	}{
		{Stored{Tasks: []Tab{owned(1), bad}}, domain.ErrConversationValue},
		{Stored{Tasks: []Tab{owned(1), twin}}, domain.ErrDuplicate},
		{Stored{Tasks: []Tab{owned(1), owned(2), owned(3), owned(4), owned(5), owned(6)}}, domain.ErrCapacity},
		{Stored{Revision: maxInteger + 1}, domain.ErrRevision},
		{Stored{
			Revision: maxInteger,
			Tasks:    []Tab{busy},
		}, domain.ErrRevision},
	} {
		refused(t, r, c.want)(r.Rehydrate(c.stored))
	}
}

// The corpus is what the TypeScript readers say about stored files. These cases
// turn on values; the others turn on JSON shape or bytes, on a lone surrogate
// written as an escape, or on an empty string where null means none, and belong
// to the codec.
func valueCases() map[string]error {
	cases := map[string]error{
		"6 tasks":                              domain.ErrCapacity,
		"running task at the largest revision": domain.ErrRevision,
		"revision 2^53":                        domain.ErrRevision,
		"duplicate taskId across tasks":        domain.ErrDuplicate,
		"duplicate sessionId across tasks":     domain.ErrDuplicate,
		"duplicate turnId across tasks":        domain.ErrDuplicate,
	}
	for _, name := range []string{
		"golden-empty", "golden-full", "golden-optional", "golden-longest", "5 tasks", "no tasks",
		"unpinned before pinned", "one value in taskId and sessionId of one task", "running task",
		"identifier is not trimmed", "label trimmed of JavaScript whitespace", "label keeps U+0085 and U+200B",
		"label 80 code points after trimming", "capability label trimmed", "url 2048 code points",
		"url 2048 code points of surrogate pairs", "url padded with spaces", "url with an uppercase scheme and host",
		"url of another scheme",
		"url with the largest port", "url with an empty port", "url with a user part",
		"url with an encoded letter in the host", "url with an IPv6 host", "url with an IPv4-mapped IPv6 host",
		"url with an upper-case scheme", "url with a short IPv4 host in hexadecimal and octal",
		"url with the largest IPv4 host of one number", "url with a number before the end of a name",
		"url with a replacement character in the path",
		"taskId 120 code points in 240 units", "sessionId 120 code points in 240 units",
		"turnId 120 code points in 240 units", "label 80 code points in 160 units",
		"requestedModel 120 code points in 240 units", "observedModel 120 code points in 240 units",
		"requestedMode 120 code points in 240 units", "observedMode 120 code points in 240 units",
		"agent workspaceId 120 code points in 240 units", "context code 160 code points in 320 units",
	} {
		cases[name] = nil
	}
	for _, name := range []string{
		"context epoch 0", "lifecycle event_driven", "lifecycle unknown word", "agent phase unknown word",
		"agent binding uppercase", "agent binding 63", "agent binding with a final newline",
		"context source unknown word", "label only whitespace", "capability label only whitespace",
		"url 2049 code points", "url 2049 code points of surrogate pairs", "url not absolute",
		"url with a space in the host", "url with a port that is not digits", "url with a negative port",
		"url with a port over 65535", "url with two ports", "url with a user part and no host",
		"url with a forbidden character in the host", "url with an encoded space in the host",
		"url with a bare percent in the host", "url with an unclosed IPv6 host", "url with an IPv6 host of two gaps",
		"url with an IPv6 zone", "url with an IPv4 address in brackets", "url with text after an IPv6 host",
		"url with an upper-case scheme and a port over 65535",
		"url with a host ending in a number that is no IPv4 address", "url with that number before a trailing dot",
		"url with a host ending in a hexadecimal prefix", "url with an IPv4 part over 255",
		"url with five numbers for a host", "url with an IPv4 host of one number past four bytes",
		"url with a digit that is not octal in an IPv4 host", "url with a replacement character in the host",
		"url with a lone surrogate in the host", "url with an encoded byte that is not UTF-8 in the host",
		"taskId empty", "taskId 120 code points and one", "sessionId empty", "sessionId 120 code points and one",
		"turnId empty", "turnId 120 code points and one", "label empty", "label 80 code points and one",
		"requestedModel 120 code points and one", "observedModel 120 code points and one",
		"requestedMode 120 code points and one", "observedMode 120 code points and one",
		"agent workspaceId empty", "agent workspaceId 120 code points and one", "context code 160 code points and one",
	} {
		cases[name] = domain.ErrConversationValue
	}
	return cases
}

// fields reads a document's values without a codec: an absent or null string is
// none.
func fields(t *testing.T, document string) Stored {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal([]byte(document), &root); err != nil {
		t.Fatal(err)
	}
	text := func(object map[string]any, key string) string {
		value, _ := object[key].(string)
		return value
	}
	stored := Stored{Revision: uint64(root["revision"].(float64))}
	for _, each := range root["tasks"].([]any) {
		object := each.(map[string]any)
		task := Tab{
			ID:              text(object, "taskId"),
			SessionID:       text(object, "sessionId"),
			TurnID:          text(object, "turnId"),
			Label:           text(object, "label"),
			RequestedModel:  text(object, "requestedModel"),
			ObservedModel:   text(object, "observedModel"),
			RequestedMode:   text(object, "requestedMode"),
			ObservedMode:    text(object, "observedMode"),
			HasComputer:     object["hasComputer"].(bool),
			Pinned:          object["pinned"].(bool),
			Lifecycle:       Lifecycle(text(object, "lifecycle")),
			ConversationURL: text(object, "conversationUrl"),
		}
		if value, present := object["agent"]; present {
			task.Agent.Presence = Cleared
			if agent, reported := value.(map[string]any); reported {
				task.Agent = AgentSummary{
					Presence:        Reported,
					Binding:         text(agent, "assignmentBindingSha256"),
					Phase:           AgentPhase(text(agent, "phase")),
					WorkspaceID:     text(agent, "workspaceId"),
					Delivery:        Delivery(text(agent, "parentDelivery")),
					Enforcement:     Enforcement(text(agent, "workspaceEnforcement")),
					ResultAvailable: agent["resultAvailable"].(bool),
					Observation:     Observation(text(agent, "observation")),
				}
			}
		}
		if value, present := object["context"]; present {
			task.Context.Presence = Cleared
			if context, reported := value.(map[string]any); reported {
				task.Context = ContextSummary{
					Presence: Reported,
					Epoch:    uint64(context["epoch"].(float64)),
					Phase:    session.Phase(text(context, "phase")),
					Source:   session.Source(text(context, "source")),
					Code:     text(context, "code"),
				}
			}
		}
		stored.Tasks = append(stored.Tasks, task)
	}
	return stored
}

func TestCorpusValues(t *testing.T) {
	data, err := os.ReadFile("../../../../../../tests/fixtures/live-task-registry-corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []map[string]any
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	cases := valueCases()
	for _, each := range corpus.Cases {
		name := each["name"].(string)
		want, chosen := cases[name]
		if !chosen {
			continue
		}
		delete(cases, name)
		t.Run(name, func(t *testing.T) {
			verdict := each["store"].(map[string]any)
			canonical, accepted := verdict["canonical"].(string)
			if refusedThere := !accepted || each["restore"] == "refused"; refusedThere != (want != nil) {
				t.Fatalf("the corpus says refused %v", refusedThere)
			}
			document, _ := each["text"].(string)
			var empty Registry
			if want != nil {
				refused(t, empty, want)(empty.Rehydrate(fields(t, document)))
				return
			}
			r := ok(t)(empty.Rehydrate(fields(t, document)))
			expected := fields(t, canonical)
			for i := range expected.Tasks {
				if expected.Tasks[i].Lifecycle == Running {
					expected.Tasks[i].Lifecycle = Unknown
					expected.Revision = fields(t, canonical).Revision + 1
				}
			}
			if r.Revision() != expected.Revision || !slices.Equal(r.Stored().Tasks, expected.Tasks) {
				t.Fatalf("%d %+v, want %d %+v", r.Revision(), r.Stored().Tasks, expected.Revision, expected.Tasks)
			}
		})
	}
	for name := range cases {
		t.Errorf("the corpus has no case %q", name)
	}
}
