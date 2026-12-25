package registry

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

var (
	unsaved = errors.Join(repo.ErrRegistryUnsaved, errors.New("disk"))
	unknown = errors.Join(repo.ErrRegistryUnknown, errors.New("disk"))
)

// kind is one change that writes: the state it needs, and the change.
type kind struct {
	name  string
	setup func(*world)
	make  func(*world) error
}

func kinds() []kind {
	nothing := func(*world) {}
	thread := func(w *world) { w.thread("t") }
	idle := func(w *world) {
		w.thread("t")
		w.settle("t", 1, registry.TurnCompleted)
	}
	begun := func(w *world) {
		w.thread("t")
		w.begin("t", 1)
	}
	inFlight := func(w *world) {
		w.thread("t")
		w.begin("t", 1)
		w.launch("t", 1)
	}
	observe := func(cmd ObserveCommand) func(*world) error {
		return func(w *world) error {
			cmd.ID, cmd.TurnID = "t", w.turnOf("t")
			_, err := w.s.Observe(background, cmd)
			return err
		}
	}
	edit := func(cmd EditCommand) func(*world) error {
		return func(w *world) error {
			cmd.ID, cmd.TurnID = "t", w.turnOf("t")
			_, err := w.s.Edit(background, cmd)
			return err
		}
	}
	failed, label, on, url := false, "label", true, "https://chatgpt.com/c/1"
	shown := registry.ActivityUnknown
	summary := registry.ContextSummary{Presence: registry.Reported, Epoch: 1, Phase: registry.ContextActive}
	reported := func(w *world) {
		w.thread("t")
		must[*ObserveResult](w.t)(w.s.Observe(background, ObserveCommand{ID: "t", TurnID: w.turnOf("t"), Context: &summary}))
	}
	ticket := ""
	return []kind{
		{"admit owner", nothing, func(w *world) error {
			_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
			return err
		}},
		{"admit thread", thread, func(w *world) error {
			_, err := w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "u", Epoch: 1})
			return err
		}},
		{"begin", idle, func(w *world) error {
			_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 2})
			return err
		}},
		{"launch", begun, func(w *world) error {
			_, err := w.s.Launch(background, LaunchCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
			return err
		}},
		{"settle", inFlight, func(w *world) error {
			_, err := w.s.Settle(background, SettleCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1, Result: registry.TurnCompleted})
			return err
		}},
		{"cancelled", func(w *world) {
			inFlight(w)
			ticket = w.ticket("t", 1)
		}, func(w *world) error { return w.cancelled(ticket, 1, registry.CancelConfirmed) }},
		{"window", idle, observe(ObserveCommand{Opened: &failed})},
		{"activity", thread, observe(ObserveCommand{Activity: &shown})},
		{"conversation", thread, observe(ObserveCommand{Conversation: &url})},
		{"agent start", thread, observe(ObserveCommand{AgentStart: agent(registry.AgentRunning)})},
		{"agent", thread, observe(ObserveCommand{Agent: agent(registry.AgentFailed)})},
		{"context cleared", reported, observe(ObserveCommand{Context: &registry.ContextSummary{Presence: registry.Cleared}})},
		{"context report", thread, observe(ObserveCommand{Context: &summary})},
		{"rename", thread, edit(EditCommand{Label: &label})},
		{"pin", thread, edit(EditCommand{Pinned: &on})},
		{"close", thread, func(w *world) error {
			_, err := w.s.Remove(background, RemoveCommand{ID: "t", TurnID: w.turnOf("t")})
			return err
		}},
	}
}

// answer is what a save says and what the file then holds.
type answer struct {
	name string
	// save is what the repository answers; written says whether it wrote.
	save    error
	written bool
	// reading overrides the read back.
	reading func() (registry.Stored, bool, error)
	want    error
	fenced  bool
}

func answers() []answer {
	other := func() (registry.Stored, bool, error) { return registry.Stored{Revision: 1000}, true, nil }
	unreadable := func() (registry.Stored, bool, error) { return registry.Stored{}, false, repo.ErrRegistryCorrupt }
	return []answer{
		{name: "saved", written: true},
		{name: "not saved", save: unsaved, want: ErrUnavailable},
		{name: "unknown, reads back new", save: unknown, written: true},
		{name: "unknown, reads back old", save: unknown, want: ErrUnavailable},
		{name: "unknown, reads back other", save: unknown, reading: other, want: ErrUnconfirmed, fenced: true},
		{name: "unknown, unreadable", save: unknown, reading: unreadable, want: ErrUnconfirmed, fenced: true},
		{name: "unclassified, reads back other", save: errors.New("disk"), reading: other, want: ErrUnconfirmed, fenced: true},
		{name: "both, reads back new", save: errors.Join(unsaved, unknown), written: true},
	}
}

func TestEverySaveAnswerForEveryKindOfChange(t *testing.T) {
	// A file that was there cannot be absent without the save being unknown.
	gone := answer{name: "unknown, file gone", save: unknown, reading: func() (registry.Stored, bool, error) {
		return registry.Stored{}, false, nil
	}, want: ErrUnconfirmed, fenced: true}
	for _, change := range kinds() {
		for _, say := range append(answers(), gone) {
			if say.name == gone.name && change.name == "admit owner" {
				continue
			}
			t.Run(change.name+"/"+say.name, func(t *testing.T) {
				w := opened(t)
				change.setup(w)
				before, file := w.read(), w.disk.held()
				w.disk.next = func(state registry.Stored) error {
					if say.written {
						w.disk.put(state)
					}
					w.disk.after = say.reading
					return say.save
				}
				if say.save == nil {
					w.disk.next = nil
				}
				confirms := w.disk.confirms
				err := change.make(w)
				if say.want == nil {
					if err != nil {
						t.Fatal(err)
					}
				} else {
					refused(t, err, say.want)
				}
				asked := 0
				if errors.Is(say.save, repo.ErrRegistryUnknown) || say.save != nil && !errors.Is(say.save, repo.ErrRegistryUnsaved) {
					asked = 1
				}
				if w.disk.confirms != confirms+asked {
					t.Fatal("confirmed", w.disk.confirms-confirms, "times")
				}
				if w.lease.holding() {
					t.Fatal("the lease stayed held")
				}
				after := w.read()
				if say.want == nil {
					// What is published is what the file holds.
					if held := w.disk.held(); held.Revision != after.Revision || same(held, file) {
						t.Fatalf("published %+v over %+v", after, held)
					}
					return
				}
				if after.Revision != before.Revision || !slices.Equal(after.Tasks, before.Tasks) {
					t.Fatalf("published %+v, was %+v", after, before)
				}
				w.disk.after = nil
				if say.fenced {
					saves := w.disk.saves
					refused(t, change.make(w), ErrUnavailable)
					_, err := w.s.Cancel(background, CancelCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
					refused(t, err, ErrUnavailable)
					_, err = w.s.Admit(background, AdmitCommand{Origin: FromOwner})
					refused(t, err, ErrUnavailable)
					if w.disk.saves != saves {
						t.Fatal("a fenced service saved")
					}
					return
				}
				// A change that was not saved may be repeated.
				if err := change.make(w); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestTheFirstSaveOfAnEmptyStoreThatReadsBackNothingWasNotSaved(t *testing.T) {
	w := opened(t)
	w.disk.next = func(registry.Stored) error { return unknown }
	_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnavailable)
	w.thread("t")
}

func TestASaveThatFoundTheLeaseLostAndMayHaveRenamedIsReadBack(t *testing.T) {
	w := opened(t)
	w.disk.next = func(state registry.Stored) error {
		w.disk.put(state)
		return errors.Join(unknown, context.Canceled)
	}
	// The caller's cancellation does not stop the read back.
	ctx, cancel := context.WithCancel(background)
	cancel()
	result, err := w.s.Admit(ctx, AdmitCommand{Origin: FromOwner})
	if err != nil || result.Revision != 1 {
		t.Fatal(result, err)
	}
}

// The new state can be read and its directory never syncs: nothing is published
// and nothing starts, in this run or in the one that opens what it left.
func TestAStateThatCannotBeMadeDurableIsNeverPublished(t *testing.T) {
	w := opened(t)
	w.thread("t")
	before := w.read()
	w.disk.unsynced = true
	_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnconfirmed)
	if after := w.read(); after.Revision != before.Revision || len(after.Tasks) != 1 || len(w.disk.held().Tasks) != 2 {
		t.Fatalf("%+v %+v", after, w.disk.held())
	}
	_, err = w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
	refused(t, err, ErrUnavailable)
	_, err = w.s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnavailable)
	must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))

	// The next run reads the visible state and may not take it either: it has to
	// save its reconciliation, or confirm what it read.
	next := New(w.parts())
	_, err = next.Open(background, OpenCommand{})
	refused(t, err, ErrUnconfirmed)
	_, err = next.Read(background, ReadQuery{})
	refused(t, err, ErrUnavailable)
	if w.disk.owned {
		t.Fatal("a refused open kept the ownership")
	}
}
