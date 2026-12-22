package registry

import "testing"

// at is one task brought to a lifecycle.
func at(t *testing.T, lifecycle Lifecycle) Registry {
	t.Helper()
	task := owned(1)
	task.Lifecycle = lifecycle
	return Registry{entries: []entry{{task: task}}, revision: 1}
}

func TestObserveMapsPageActivityToTheLifecycle(t *testing.T) {
	// The result for each lifecycle above, in order.
	for activity, want := range map[Activity][]Lifecycle{
		ActivityIdle:    {Idle, Completed, Cancelled, Completed, Failed, Unknown},
		ActivityRunning: {Running, Running, Running, Running, Running, Running},
		ActivityUnknown: {Unknown, Unknown, Unknown, Unknown, Unknown, Unknown},
	} {
		for i, from := range lifecycles {
			r := at(t, from)
			next := ok(t)(r.Observe("task-1", activity))
			task, _ := next.Task("task-1")
			step := uint64(0)
			if want[i] != from {
				step = 1
			}
			if task.Lifecycle != want[i] || next.Revision() != 1+step {
				t.Errorf("%s seen %s: %s at %d, want %s", from, activity, task.Lifecycle, next.Revision(), want[i])
			}
		}
	}
	r := at(t, Idle)
	refused(t, r, ErrMissing)(r.Observe("missing", ActivityRunning))
	refused(t, r, ErrValue)(r.Observe("task-1", "failed"))
}

func TestWindowRecordsAFailedLoadWithoutResolvingAnything(t *testing.T) {
	for opened, want := range map[bool][]Lifecycle{
		true:  {Idle, Running, Cancelled, Completed, Idle, Unknown},
		false: {Failed, Running, Failed, Completed, Failed, Unknown},
	} {
		for i, from := range lifecycles {
			next := ok(t)(at(t, from).Window("task-1", opened))
			if task, _ := next.Task("task-1"); task.Lifecycle != want[i] {
				t.Errorf("%s with opened %v: %s, want %s", from, opened, task.Lifecycle, want[i])
			}
		}
	}
	r := at(t, Idle)
	refused(t, r, ErrMissing)(r.Window("missing", true))
}

func TestAgentSummaryIsStoredOnItsTask(t *testing.T) {
	r := admit(t, Registry{}, 1)
	agent := summary(AgentRunning, DeliveryNone)
	agent.Enforcement = EnforcementNone
	refused(t, r, ErrMissing)(r.SetAgent("missing", agent))
	r = ok(t)(r.SetAgent("task-1", agent))
	want := owned(1)
	want.Agent = agent
	if task, _ := r.Task("task-1"); task.Task != want || r.Revision() != 2 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	if again := ok(t)(r.SetAgent("task-1", agent)); again.Revision() != 2 {
		t.Fatal(again.Revision())
	}
	refused(t, r, ErrValue)(r.SetAgent("task-1", AgentSummary{}))
	refused(t, r, ErrValue)(r.SetAgent("task-1", AgentSummary{Presence: Cleared, Phase: AgentFailed}))
}

func TestAClearedSummaryIsNotAnAbsentOne(t *testing.T) {
	r := admit(t, Registry{}, 1)
	// Clearing what was never there writes no null.
	cleared := ok(t)(r.SetAgent("task-1", AgentSummary{Presence: Cleared}))
	cleared = ok(t)(cleared.SetContext("task-1", ContextSummary{Presence: Cleared}))
	if task, _ := cleared.Task("task-1"); task.Task != owned(1) || cleared.Revision() != 1 {
		t.Fatalf("%d %+v", cleared.Revision(), task)
	}
	r = ok(t)(r.SetAgent("task-1", summary(AgentFailed, DeliveryNone)))
	r = ok(t)(r.SetContext("task-1", ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextActive}))
	r = ok(t)(r.SetAgent("task-1", AgentSummary{Presence: Cleared}))
	r = ok(t)(r.SetContext("task-1", ContextSummary{Presence: Cleared}))
	task, _ := r.Task("task-1")
	if task.Agent.Presence != Cleared || task.Context.Presence != Cleared || r.Revision() != 5 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	if again := ok(t)(r.SetAgent("task-1", AgentSummary{Presence: Cleared})); again.Revision() != 5 {
		t.Fatal(again.Revision())
	}
}

func TestContextSummaryIsStoredOnItsTask(t *testing.T) {
	r := admit(t, Registry{}, 1)
	context := ContextSummary{Presence: Reported, Epoch: 2, Phase: ContextRequested, Source: SourceHistory}
	refused(t, r, ErrMissing)(r.SetContext("missing", context))
	r = ok(t)(r.SetContext("task-1", context))
	want := owned(1)
	want.Context = context
	if task, _ := r.Task("task-1"); task.Task != want || r.Revision() != 2 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	if again := ok(t)(r.SetContext("task-1", context)); again.Revision() != 2 {
		t.Fatal(again.Revision())
	}
	refused(t, r, ErrValue)(r.SetContext("task-1", ContextSummary{}))
	context.Epoch = 0
	refused(t, r, ErrValue)(r.SetContext("task-1", context))
}

func TestStartAgentLetsOneAgentOweAResult(t *testing.T) {
	r := admit(t, Registry{}, 1, 2)
	start := summary(AgentRunning, DeliveryNone)
	refused(t, r, ErrMissing)(r.StartAgent("missing", start))
	refused(t, r, ErrValue)(r.StartAgent("task-1", summary(AgentCompleted, DeliveryNone)))
	refused(t, r, ErrValue)(r.StartAgent("task-1", AgentSummary{Presence: Cleared}))
	invalid := start
	invalid.WorkspaceID = ""
	refused(t, r, ErrValue)(r.StartAgent("task-1", invalid))

	started := ok(t)(r.StartAgent("task-1", start))
	if task, _ := started.Task("task-1"); task.Agent != start || started.Revision() != 3 {
		t.Fatalf("%d %+v", started.Revision(), task)
	}
	for _, owed := range []AgentSummary{start, summary(AgentCompleted, DeliveryPending), summary(AgentCompleted, DeliveryNone)} {
		busy := ok(t)(r.SetAgent("task-1", owed))
		refused(t, busy, ErrBusy)(busy.StartAgent("task-1", start))
		refused(t, busy, ErrBusy)(busy.StartAgent("task-2", start))
	}
	for _, done := range []AgentSummary{summary(AgentCompleted, DeliveryAcknowledged), summary(AgentFailed, DeliveryNone), summary(AgentCancelled, DeliveryNone)} {
		free := ok(t)(r.SetAgent("task-1", done))
		ok(t)(free.StartAgent("task-1", start))
		ok(t)(free.StartAgent("task-2", start))
	}
}

func TestAnUnknownAssignmentIsNeverStartedOver(t *testing.T) {
	r := ok(t)(admit(t, Registry{}, 1, 2).SetAgent("task-1", summary(AgentUnknown, DeliveryPending)))
	refused(t, r, ErrUnresolved)(r.StartAgent("task-1", summary(AgentRunning, DeliveryNone)))
	// Another task's Agent is not held back by it, and then comes first.
	r = ok(t)(r.StartAgent("task-2", summary(AgentRunning, DeliveryNone)))
	refused(t, r, ErrBusy)(r.StartAgent("task-1", summary(AgentRunning, DeliveryNone)))
	// What the Agent's owner observes still replaces it.
	ok(t)(r.SetAgent("task-1", summary(AgentCompleted, DeliveryAcknowledged)))
}

func TestConversationURLIsStoredWithoutARevisionStep(t *testing.T) {
	r := admit(t, Registry{}, 1)
	next := ok(t)(r.SetConversation("task-1", "  https://chatgpt.com/c/a\n "))
	if next.Stored().Tasks[0].ConversationURL != "https://chatgpt.com/c/a" || next.Revision() != 1 {
		t.Fatalf("%d %+v", next.Revision(), next.Stored().Tasks[0])
	}
	if r.Stored().Tasks[0].ConversationURL != "" {
		t.Fatal("the input changed")
	}
	cleared := ok(t)(next.SetConversation("task-1", ""))
	if cleared.Stored().Tasks[0].ConversationURL != "" || cleared.Revision() != 1 {
		t.Fatalf("%+v", cleared.Stored().Tasks[0])
	}
	refused(t, r, ErrValue)(r.SetConversation("task-1", "/c/a"))
	refused(t, r, ErrMissing)(r.SetConversation("missing", "https://chatgpt.com/c/a"))
}
