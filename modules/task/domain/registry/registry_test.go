package registry

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// ok takes a transition that must succeed.
func ok(t *testing.T) func(Registry, error) Registry {
	return func(next Registry, err error) Registry {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
}

// refused takes a transition that must refuse and leave the state as it was.
func refused(t *testing.T, before Registry, want error) func(Registry, error) {
	return func(next Registry, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("error %v, want %v", err, want)
		}
		if !reflect.DeepEqual(next, before) {
			t.Fatalf("a refusal changed the state: %+v", next)
		}
	}
}

func admit(t *testing.T, r Registry, indexes ...int) Registry {
	t.Helper()
	for _, i := range indexes {
		task := owned(i)
		r = ok(t)(r.AdmitOwner(task.ID, task.SessionID, task.TurnID))
	}
	return r
}

// held is the stored form of one live task.
func held(r Registry, id string) Task {
	i := r.find(id)
	if i < 0 {
		return Task{}
	}
	return r.entries[i].task
}

func ids(r Registry) []string {
	var found []string
	for _, task := range r.Stored().Tasks {
		found = append(found, task.ID)
	}
	return found
}

func TestZeroValueIsEmpty(t *testing.T) {
	var r Registry
	if r.Revision() != 0 || len(r.Live()) != 0 || len(r.Stored().Tasks) != 0 {
		t.Fatalf("%+v", r.Stored())
	}
	if _, found := r.Task("task-1"); found {
		t.Fatal("found a task in an empty registry")
	}
}

func TestReadsAreCopies(t *testing.T) {
	r := admit(t, Registry{}, 1)
	stored, live := r.Stored(), r.Live()
	stored.Tasks[0].Label, live[0].Label = "changed", "changed"
	if task, found := r.Task("task-1"); !found || task.Label != owned(1).Label || held(r, "task-1") != owned(1) || task.TurnInFlight {
		t.Fatalf("%+v", task)
	}
}

// What is published is the task without its stored address, and with its turn.
func TestLiveIsTheTaskWithoutItsStoredAddress(t *testing.T) {
	task := owned(1)
	task.ObservedModel, task.ObservedMode, task.HasComputer, task.Pinned = "model", "mode", true, true
	task.Agent = summary(AgentFailed, DeliveryNone)
	task.Context = ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextActive}
	task.ConversationURL = "https://chatgpt.com/c/a"
	r := ok(t)(Registry{}.Restore(Stored{Tasks: []Task{task}}))
	r = ok(t)(ok(t)(r.Open("task-1", 1)).Launch("task-1", 1))
	// The mark of the turn moved the task.
	task.Lifecycle = Running
	found, _ := r.Task("task-1")
	if !slices.Equal(r.Live(), []Live{found}) {
		t.Fatalf("%+v and %+v", r.Live(), found)
	}
	stored, live := reflect.ValueOf(task), reflect.ValueOf(found)
	for i := range stored.NumField() {
		name := stored.Type().Field(i).Name
		if name == "ConversationURL" {
			if live.FieldByName(name).IsValid() {
				t.Fatal("the address is published")
			}
			continue
		}
		if !live.FieldByName(name).Equal(stored.Field(i)) {
			t.Errorf("%s: %v, want %v", name, live.FieldByName(name), stored.Field(i))
		}
	}
	if !found.TurnInFlight || live.NumField() != stored.NumField() {
		t.Fatalf("%+v", found)
	}
}

func TestTransitionsOfOneStateDoNotShareIt(t *testing.T) {
	base := admit(t, ok(t)(Registry{}.Restore(Stored{Tasks: make([]Task, 0, Capacity)})), 1, 2, 3)
	first := admit(t, base, 4)
	second := admit(t, base, 5)
	ok(t)(base.Close("task-1"))
	ok(t)(base.Pin("task-3", true))
	ok(t)(base.Rename("task-1", "Other"))
	if got := ids(first); !slices.Equal(got, []string{"task-1", "task-2", "task-3", "task-4"}) {
		t.Fatal(got)
	}
	if got := ids(second); !slices.Equal(got, []string{"task-1", "task-2", "task-3", "task-5"}) {
		t.Fatal(got)
	}
	if held(base, "task-1") != owned(1) || len(base.Live()) != 3 {
		t.Fatalf("%+v", base.Stored())
	}
}

func TestRevisionNeverExceedsWhatAReaderHolds(t *testing.T) {
	idle := owned(1)
	r := ok(t)(Registry{}.Restore(Stored{Revision: maxInteger, Tasks: []Task{idle}}))
	refused(t, r, ErrRevision)(r.AdmitOwner("task-2", "session-2", "turn-2"))
	refused(t, r, ErrRevision)(r.Rename("task-1", "Other"))
	refused(t, r, ErrRevision)(r.Pin("task-1", true))
	refused(t, r, ErrRevision)(r.Close("task-1"))
	refused(t, r, ErrRevision)(r.Open("task-1", 1))
	// The mark takes the last step, so the flight has none left.
	marked := ok(t)(ok(t)(Registry{}.Restore(Stored{Revision: maxInteger - 1, Tasks: []Task{idle}})).Open("task-1", 1))
	refused(t, marked, ErrRevision)(marked.Launch("task-1", 1))
	// What is no change stays allowed, and so does what takes no step.
	ok(t)(r.Rename("task-1", idle.Label))
	ok(t)(r.SetConversation("task-1", "https://chatgpt.com/c/a"))
}

func snapshot(r Registry) Registry {
	return Registry{revision: r.revision, entries: slices.Clone(r.entries)}
}

func same(a, b Registry) bool {
	return a.revision == b.revision && slices.Equal(a.entries, b.entries)
}

// driver makes random transitions. Its pools are small, so that identities
// collide, also across kinds, and the limit is reached.
type driver struct {
	random  *rand.Rand
	epochs  map[string]uint64
	tickets []Ticket
}

func (d *driver) pick(values ...string) string { return values[d.random.IntN(len(values))] }

func (d *driver) step(r Registry) (string, Registry, error) {
	id := d.pick("a", "b", "c", "d", "e", "f", "g")
	if len(r.entries) > 0 && d.random.IntN(3) > 0 {
		id = r.entries[d.random.IntN(len(r.entries))].task.ID
	}
	epoch := d.epochs[id]
	if d.random.IntN(8) == 0 && epoch > 0 {
		epoch--
	}
	agent := AgentSummary{
		Presence: Reported, WorkspaceID: "w", Delivery: Delivery(d.pick("not_applicable", "pending", "acknowledged")),
		Enforcement: EnforcementVerified,
		Phase:       AgentPhase(d.pick("running", "completed", "cancelled", "failed", "outcome_unknown")),
	}
	var next Registry
	var err error
	op := d.pick("owner", "thread", "open", "launch", "settle", "start", "finish", "observe", "window",
		"assign", "agent", "context", "conversation", "rename", "pin", "close")
	if d.random.IntN(60) == 0 {
		op = "restart"
	}
	switch op {
	case "owner":
		next, err = r.AdmitOwner(id, d.pick("a", "s", "t", "u", "v", "w", "x", "y"), d.pick("a", "s", "1", "2", "3", "4", "5", "6", "7", "8"))
	case "thread":
		next, err = r.AdmitThread(id, d.pick("1", "2", "3", "4", "5", "6", "7", "8"))
	case "open":
		if d.random.IntN(2) == 0 {
			d.epochs[id]++
			epoch = d.epochs[id]
		}
		next, err = r.Open(id, epoch)
	case "launch":
		next, err = r.Launch(id, epoch)
	case "settle":
		next, err = r.Settle(id, epoch, TurnResult(d.pick("completed", "outcome_unknown")))
	case "start":
		var ticket Ticket
		ticket, err = r.StartCancel(id, epoch)
		next = r
		if err == nil {
			d.tickets = append(d.tickets, ticket)
		}
	case "finish":
		ticket := Ticket{TaskID: id}
		if len(d.tickets) > 0 {
			ticket = d.tickets[len(d.tickets)-1-d.random.IntN(min(3, len(d.tickets)))]
		}
		next, err = r.FinishCancel(ticket, d.epochs[ticket.TaskID], CancelResult(d.pick("cancelled", "outcome_unknown")))
	case "observe":
		next, err = r.Observe(id, Activity(d.pick("idle", "running", "outcome_unknown")))
	case "window":
		next, err = r.Window(id, d.random.IntN(2) == 0)
	case "assign":
		agent.Phase = AgentRunning
		next, err = r.StartAgent(id, agent)
	case "agent":
		if d.random.IntN(5) == 0 {
			agent = AgentSummary{Presence: Cleared}
		}
		next, err = r.SetAgent(id, agent)
	case "context":
		next, err = r.SetContext(id, ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextStage(d.pick("active", "blocked", "outcome_unknown"))})
	case "conversation":
		next, err = r.SetConversation(id, d.pick("", "https://chatgpt.com/c/a", "https://chatgpt.com/c/b"))
	case "rename":
		next, err = r.Rename(id, d.pick(" ", "One", "Two ", "ChatGPT task 1", "Codex task 2"))
	case "pin":
		next, err = r.Pin(id, d.random.IntN(2) == 0)
	case "close":
		// Closing less often than admitting keeps the registry full.
		if d.random.IntN(2) == 0 {
			next, err = r.Close(id)
		} else {
			next = r
		}
	case "restart":
		// A new run has no turns, and its routes count from the start.
		next, err = Registry{}.Restore(r.Stored())
		if err == nil {
			d.epochs, d.tickets = map[string]uint64{}, nil
		}
	}
	return op, next, err
}

func holds(t *testing.T, r Registry) {
	t.Helper()
	tasks := r.Stored().Tasks
	if len(tasks) > 5 {
		t.Fatalf("%d tasks", len(tasks))
	}
	seen := map[[2]string]bool{}
	unpinned := false
	for _, task := range tasks {
		for _, identity := range [][2]string{{"task", task.ID}, {"session", task.SessionID}, {"turn", task.TurnID}} {
			if seen[identity] {
				t.Fatalf("duplicate %v in %+v", identity, tasks)
			}
			seen[identity] = true
		}
		if task.Pinned && unpinned {
			t.Fatalf("a pinned task after an unpinned one: %+v", tasks)
		}
		unpinned = unpinned || !task.Pinned
		if normalized, err := task.normalized(); err != nil || normalized != task {
			t.Fatalf("an unstorable task %+v: %v", task, err)
		}
	}
	if _, err := (Registry{}).Restore(r.Stored()); err != nil {
		t.Fatalf("the state cannot be restored: %v", err)
	}
}

func TestRandomTransitionsKeepTheInvariants(t *testing.T) {
	random := rand.New(rand.NewPCG(20261222, 5))
	done, refusals := map[string]int{}, map[error]int{}
	for range 300 {
		d := &driver{random: random, epochs: map[string]uint64{}}
		var r Registry
		for range 300 {
			before := snapshot(r)
			op, next, err := d.step(r)
			if !same(r, before) {
				t.Fatalf("%s changed its input", op)
			}
			if err != nil {
				refusals[err]++
				if op != "start" && !same(next, before) {
					t.Fatalf("%s: a refusal changed the state: %v", op, err)
				}
				continue
			}
			done[op]++
			if next.Revision() < r.Revision() {
				t.Fatalf("%s lowered the revision from %d to %d", op, r.Revision(), next.Revision())
			}
			if op != "restart" && slices.Equal(r.Live(), next.Live()) != (r.Revision() == next.Revision()) {
				t.Fatalf("%s: revision %d to %d for %+v to %+v", op, r.Revision(), next.Revision(), r.Live(), next.Live())
			}
			if op == "launch" && !slices.EqualFunc(r.Live(), next.Live(), func(a, b Live) bool { return a.Lifecycle == b.Lifecycle }) {
				t.Fatalf("launch wrote a lifecycle: %+v to %+v", r.Live(), next.Live())
			}
			holds(t, next)
			// Another transition of the same state leaves the first one's result.
			kept := snapshot(next)
			d2 := &driver{random: random, epochs: map[string]uint64{}}
			if other, _, _ := d2.step(r); !same(next, kept) || !same(r, before) {
				t.Fatalf("%s shared its state with %s", other, op)
			}
			r = next
		}
	}
	for _, op := range []string{"owner", "thread", "open", "launch", "settle", "start", "finish", "observe", "window",
		"assign", "agent", "context", "conversation", "rename", "pin", "close", "restart"} {
		if done[op] == 0 {
			t.Errorf("no %s ever succeeded", op)
		}
	}
	for _, want := range []error{ErrCapacity, ErrDuplicate, ErrMissing, ErrIdle, ErrStale, ErrBusy, ErrUnresolved, ErrValue} {
		if refusals[want] == 0 {
			t.Errorf("never refused with %v", want)
		}
	}
}
