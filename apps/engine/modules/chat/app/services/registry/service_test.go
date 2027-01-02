package registry

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var background = context.Background()

// disk stands for the repository. It keeps the state that can be read, which is
// durable only once it was saved or confirmed without fault.
type disk struct {
	mu    sync.Mutex
	state conversation.Stored
	found bool
	// owned is set while an owner holds it; owning answers an Own before that.
	owned  bool
	owning func() (bool, error)
	// saves, loads, confirms and closes count the calls; nothing else may touch
	// the disk.
	saves    int
	loads    int
	confirms int
	closes   int
	// next, if set, answers the next save instead of writing.
	next func(conversation.Stored) error
	// after, if set, is what every later read sees.
	after func() (conversation.Stored, bool, error)
	// unsynced is a directory whose sync keeps failing.
	unsynced bool
	// during runs inside every save, before it writes.
	during func()
	// released answers a Close.
	released error
}

var (
	_ repoport.Registry = (*disk)(nil)
	_ repoport.Owned    = (*ownership)(nil)
)

func (d *disk) OwnRegistry(context.Context) (*repoport.OwnRegistryResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.owning != nil {
		if busy, err := d.owning(); busy || err != nil {
			return &repoport.OwnRegistryResult{
				Owned: nil,
				Busy:  busy,
			}, err
		}
	}
	if d.owned {
		return &repoport.OwnRegistryResult{
			Owned: nil,
			Busy:  true,
		}, nil
	}
	d.owned = true
	return &repoport.OwnRegistryResult{
		Owned: &ownership{d: d},
		Busy:  false,
	}, nil
}

type ownership struct {
	d      *disk
	closed bool
}

// read is what can be read; the disk's lock is held.
func (o *ownership) read() (conversation.Stored, bool, error) {
	if o.closed {
		return conversation.Stored{}, false, repoport.ErrRegistryUnreadable
	}
	if o.d.after != nil {
		return o.d.after()
	}
	return clone(o.d.state), o.d.found, nil
}

func (o *ownership) FindRegistry(context.Context) (*conversation.Stored, error) {
	o.d.mu.Lock()
	defer o.d.mu.Unlock()
	o.d.loads++
	record, found, err := o.read()
	if !found {
		return nil, err
	}
	return &record, err
}

func (o *ownership) SaveRegistry(_ context.Context, p repoport.SaveRegistryParams) error {
	d := o.d
	d.mu.Lock()
	d.saves++
	during, next, closed, unsynced := d.during, d.next, o.closed, d.unsynced
	d.next = nil
	d.mu.Unlock()
	if closed {
		return repoport.ErrRegistryUnsaved
	}
	if during != nil {
		during()
	}
	if p.Hold != nil {
		if err := p.Hold.Verify(); err != nil {
			return errors.Join(repoport.ErrRegistryUnsaved, err)
		}
	}
	if next != nil {
		return next(clone(p.State))
	}
	d.put(p.State)
	if unsynced {
		return repoport.ErrRegistryUnknown
	}
	return nil
}

func (o *ownership) ConfirmRegistry(ctx context.Context, p repoport.ConfirmRegistryParams) error {
	o.d.mu.Lock()
	defer o.d.mu.Unlock()
	o.d.confirms++
	if ctx.Err() != nil {
		return repoport.ErrRegistryUnknown
	}
	got, found, err := o.read()
	switch {
	case err != nil:
		return errors.Join(repoport.ErrRegistryUnknown, err)
	case found && same(got, p.Next):
		if o.d.unsynced {
			return repoport.ErrRegistryUnknown
		}
		return nil
	case !found && p.Previous == nil, found && p.Previous != nil && same(got, *p.Previous):
		return repoport.ErrRegistryUnsaved
	}
	return repoport.ErrRegistryUnknown
}

func (o *ownership) Close() error {
	o.d.mu.Lock()
	defer o.d.mu.Unlock()
	if o.closed {
		return nil
	}
	o.closed, o.d.owned = true, false
	o.d.closes++
	return o.d.released
}

func (d *disk) put(state conversation.Stored) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state, d.found = clone(state), true
}

func (d *disk) held() conversation.Stored {
	d.mu.Lock()
	defer d.mu.Unlock()
	return clone(d.state)
}

func clone(state conversation.Stored) conversation.Stored {
	state.Tasks = slices.Clone(state.Tasks)
	return state
}

// leases stands for the lease port: one holder at a time, as the kernel lock.
type leases struct {
	mu    sync.Mutex
	taken bool
	// count is how many holds were given.
	count    int
	busy     bool
	lost     bool
	failure  error
	released error
	// acquiring runs before every acquisition.
	acquiring func()
}

var _ clientport.Lease = (*leases)(nil)

func (l *leases) Acquire(context.Context) (*clientport.AcquireResult, error) {
	if l.acquiring != nil {
		l.acquiring()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure != nil {
		return &clientport.AcquireResult{
			Hold: nil,
			Busy: false,
		}, l.failure
	}
	if l.busy || l.taken {
		return &clientport.AcquireResult{
			Hold: nil,
			Busy: true,
		}, nil
	}
	l.taken = true
	l.count++
	return &clientport.AcquireResult{
		Hold: hold{l},
		Busy: false,
	}, nil
}

func (l *leases) holding() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.taken
}

type hold struct {
	l *leases
}

func (h hold) Verify() error {
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	if h.l.lost || !h.l.taken {
		return clientport.ErrLeaseLost
	}
	return nil
}

func (h hold) Release() error {
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	h.l.taken = false
	return h.l.released
}

type fixed struct{}

func (fixed) Now() time.Time { return time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC) }

type counter struct {
	mu      sync.Mutex
	made    int
	failure error
}

func (c *counter) NewID() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return "", c.failure
	}
	c.made++
	return "id-" + strconv.Itoa(c.made), nil
}

type lines struct {
	all []string
}

func (l *lines) Println(values ...any) {
	for _, value := range values {
		text, _ := value.(string)
		l.all = append(l.all, text)
	}
}

type world struct {
	t     *testing.T
	disk  *disk
	lease *leases
	ids   *counter
	log   *lines
	s     *Service
}

// fresh is a service that was not opened yet.
func fresh(t *testing.T) *world {
	t.Helper()
	w := &world{
		t:     t,
		disk:  &disk{},
		lease: &leases{},
		ids:   &counter{},
		log:   &lines{},
	}
	w.s = New(w.parts())
	return w
}

func (w *world) parts() Deps {
	return Deps{
		Repository: w.disk,
		Lease:      w.lease,
		Now:        fixed{}.Now,
		IDs:        w.ids,
		Log:        w.log,
		Gate:       &sync.Mutex{},
		Setup:      taskSetup(func(context.Context) bool { return true }),
		Contexts:   &contexts{},
	}
}

func opened(t *testing.T) *world {
	t.Helper()
	w := fresh(t)
	if _, err := w.s.OpenRegistry(background, OpenRegistryCommand{}); err != nil {
		t.Fatal(err)
	}
	return w
}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func refused(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("answered %v, want %v", err, want)
	}
}

// turnOf is the TurnID the admission of a task answered with, empty when there
// is no such task.
func (w *world) turnOf(id string) string {
	task, _ := w.s.state.Tab(id)
	return task.TurnID
}

// admit adds an idle task and answers its identity.
func (w *world) admit() string {
	w.t.Helper()
	return must[*AdmitTaskResult](w.t)(w.s.AdmitTask(background)).Task.ID
}

// run is a page that answers in the task.
func (w *world) run(id string) {
	w.t.Helper()
	activity := conversation.ActivityRunning
	must[*ObserveTaskResult](w.t)(w.s.ObserveTask(background, ObserveTaskCommand{
		ID:       id,
		TurnID:   w.turnOf(id),
		Activity: &activity,
	}))
}

func (w *world) ticket(id string) string {
	w.t.Helper()
	return must[*CancelTaskResult](w.t)(w.s.CancelTask(background, CancelTaskCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	})).Ticket
}

func (w *world) cancelled(ticket string, result turn.CancelResult) error {
	_, err := w.s.RecordCancellation(background, RecordCancellationCommand{
		Ticket: ticket,
		Result: result,
	})
	return err
}

func (w *world) read() State {
	w.t.Helper()
	return must[*ReadRegistryResult](w.t)(w.s.ReadRegistry(background)).State
}

func (w *world) task(id string) Task {
	w.t.Helper()
	for _, task := range w.read().Tasks {
		if task.ID == id {
			return task
		}
	}
	w.t.Fatal("no task", id)
	return Task{}
}

func (w *world) lifecycle(id string, want conversation.Lifecycle) {
	w.t.Helper()
	if got := w.task(id).Lifecycle; got != want {
		w.t.Fatalf("lifecycle %q, want %q", got, want)
	}
}

func TestNothingIsTouchedOrAnsweredBeforeOpen(t *testing.T) {
	w := fresh(t)
	on, label := true, "label"
	calls := map[string]func() error{
		"read":  func() error { _, err := w.s.ReadRegistry(background); return err },
		"admit": func() error { _, err := w.s.AdmitTask(background); return err },
		"cancel": func() error {
			_, err := w.s.CancelTask(background, CancelTaskCommand{
				ID:     "t",
				TurnID: w.turnOf("t"),
			})
			return err
		},
		"cancelled": func() error { return w.cancelled("ticket", turn.CancelConfirmed) },
		"window": func() error {
			_, err := w.s.ObserveTask(background, ObserveTaskCommand{
				ID:     "t",
				TurnID: w.turnOf("t"),
				Opened: &on,
			})
			return err
		},
		"context": func() error {
			_, err := w.s.ObserveTask(background, ObserveTaskCommand{
				ID:      "t",
				TurnID:  w.turnOf("t"),
				Context: &conversation.ContextSummary{},
			})
			return err
		},
		"edit": func() error {
			_, err := w.s.EditTask(background, EditTaskCommand{
				ID:     "t",
				TurnID: w.turnOf("t"),
				Label:  &label,
			})
			return err
		},
		"close": func() error {
			_, err := w.s.RemoveTask(background, RemoveTaskCommand{
				ID:     "t",
				TurnID: w.turnOf("t"),
			})
			return err
		},
		"drain": func() error { _, err := w.s.DrainRegistry(background); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if w.disk.owned || w.disk.saves != 0 || w.disk.loads != 0 || w.disk.confirms != 0 || w.lease.count != 0 || w.ids.made != 0 {
		t.Fatal(w.disk.saves, w.disk.loads, w.lease.count, w.ids.made)
	}
}

func TestEveryAnswerCarriesTheStoredAddress(t *testing.T) {
	w := opened(t)
	id := w.admit()
	url := "https://chatgpt.com/c/1"
	seen := must[*ObserveTaskResult](t)(w.s.ObserveTask(background, ObserveTaskCommand{
		ID:           id,
		TurnID:       w.turnOf(id),
		Conversation: &url,
	}))
	if seen.Task == nil || seen.Task.ConversationURL != url || w.task(id).ConversationURL != url ||
		w.disk.held().Tasks[0].ConversationURL != url {
		t.Fatalf("%+v", seen)
	}
}

func TestTheRefusalsKeepTheirCodesAndCertainty(t *testing.T) {
	for _, c := range []struct {
		err  *failure.Error
		code string
		kind failure.Kind
	}{
		{ErrUnavailable, "TASK_STATE_UNAVAILABLE", failure.Refused},
		{errUnready, "TASK_STATE_UNAVAILABLE", failure.Unavailable},
		{errExcluded, "TASK_ROUTE_UNAVAILABLE", failure.Refused},
		{errIdentity, "TASK_IDENTITY_INVALID", failure.Refused},
		{errDraining, "TASK_OPERATION_IN_PROGRESS", failure.Refused},
		{errUnconfirmed, "TASK_STATE_UNCONFIRMED", failure.Unknown},
	} {
		if c.err.Code() != c.code || failure.Of(c.err) != c.kind {
			t.Fatal(c.code, c.err.Code(), failure.Of(c.err))
		}
	}
}

// contexts is a labelled double of what keeps the tasks' conversations.
type contexts struct {
	asked   [][]string
	loaded  []bool
	found   capabilityport.ContextRecovery
	err     error
	deleted []string
	// during runs inside a recovery.
	during func(context.Context)
}

func (c *contexts) Recover(ctx context.Context, params capabilityport.RecoverContextParams) (capabilityport.ContextRecovery, error) {
	c.asked, c.loaded = append(c.asked, slices.Clone(params.Tasks)), append(c.loaded, params.Loaded)
	if c.during != nil {
		c.during(ctx)
	}
	return c.found, c.err
}

func (c *contexts) Delete(_ context.Context, task string) error {
	c.deleted = append(c.deleted, task)
	return c.err
}

// keeping is an opened service over contexts, whose file held the tasks that an
// earlier run admitted.
func keeping(t *testing.T, tasks int) (*world, *contexts) {
	t.Helper()
	w, kept := opened(t), &contexts{}
	for range tasks {
		w.admit()
	}
	if err := w.s.CloseRegistry(background); err != nil {
		t.Fatal(err)
	}
	parts := w.parts()
	parts.Contexts = kept
	w.s = New(parts)
	must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
	return w, kept
}

var (
	unsaved = errors.Join(repoport.ErrRegistryUnsaved, errors.New("disk"))
	unknown = errors.Join(repoport.ErrRegistryUnknown, errors.New("disk"))
)

// kind is one change that writes: the state it needs, and the change.
type kind struct {
	name  string
	setup func(*world)
	make  func(*world) error
}

func kinds() []kind {
	nothing := func(*world) {}
	id := ""
	idle := func(w *world) { id = w.admit() }
	running := func(w *world) {
		idle(w)
		w.run(id)
	}
	observe := func(cmd ObserveTaskCommand) func(*world) error {
		return func(w *world) error {
			cmd.ID, cmd.TurnID = id, w.turnOf(id)
			_, err := w.s.ObserveTask(background, cmd)
			return err
		}
	}
	edit := func(cmd EditTaskCommand) func(*world) error {
		return func(w *world) error {
			cmd.ID, cmd.TurnID = id, w.turnOf(id)
			_, err := w.s.EditTask(background, cmd)
			return err
		}
	}
	failed, label, on, url := false, "label", true, "https://chatgpt.com/c/1"
	shown := conversation.ActivityUnknown
	summary := conversation.ContextSummary{
		Presence: conversation.Reported,
		Epoch:    1,
		Phase:    session.Active,
	}
	reported := func(w *world) {
		idle(w)
		must[*ObserveTaskResult](w.t)(w.s.ObserveTask(background, ObserveTaskCommand{
			ID:      id,
			TurnID:  w.turnOf(id),
			Context: &summary,
		}))
	}
	ticket := ""
	return []kind{
		{"admit", nothing, func(w *world) error {
			_, err := w.s.AdmitTask(background)
			return err
		}},
		{"cancelled", func(w *world) {
			running(w)
			ticket = w.ticket(id)
		}, func(w *world) error { return w.cancelled(ticket, turn.CancelConfirmed) }},
		{"window", idle, observe(ObserveTaskCommand{Opened: &failed})},
		{"activity", idle, observe(ObserveTaskCommand{Activity: &shown})},
		{"conversation", idle, observe(ObserveTaskCommand{Conversation: &url})},
		{"context cleared", reported, observe(ObserveTaskCommand{Context: &conversation.ContextSummary{Presence: conversation.Cleared}})},
		{"context report", idle, observe(ObserveTaskCommand{Context: &summary})},
		{"rename", idle, edit(EditTaskCommand{Label: &label})},
		{"pin", idle, edit(EditTaskCommand{Pinned: &on})},
		{"close", idle, func(w *world) error {
			_, err := w.s.RemoveTask(background, RemoveTaskCommand{
				ID:     id,
				TurnID: w.turnOf(id),
			})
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
	reading func() (conversation.Stored, bool, error)
	want    error
	fenced  bool
}

func answers() []answer {
	other := func() (conversation.Stored, bool, error) { return conversation.Stored{Revision: 1000}, true, nil }
	unreadable := func() (conversation.Stored, bool, error) {
		return conversation.Stored{}, false, repoport.ErrRegistryCorrupt
	}
	return []answer{
		{name: "saved", written: true},
		{name: "not saved", save: unsaved, want: ErrUnavailable},
		{name: "unknown, reads back new", save: unknown, written: true},
		{name: "unknown, reads back old", save: unknown, want: ErrUnavailable},
		{name: "unknown, reads back other", save: unknown, reading: other, want: errUnconfirmed, fenced: true},
		{name: "unknown, unreadable", save: unknown, reading: unreadable, want: errUnconfirmed, fenced: true},
		{
			name:    "unclassified, reads back other",
			save:    errors.New("disk"),
			reading: other,
			want:    errUnconfirmed,
			fenced:  true,
		},
		{name: "both, reads back new", save: errors.Join(unsaved, unknown), written: true},
	}
}

func TestEverySaveAnswerForEveryKindOfChange(t *testing.T) {
	// A file that was there cannot be absent without the save being unknown.
	gone := answer{
		name: "unknown, file gone",
		save: unknown,
		reading: func() (conversation.Stored, bool, error) {
			return conversation.Stored{}, false, nil
		},
		want:   errUnconfirmed,
		fenced: true,
	}
	for _, change := range kinds() {
		for _, say := range append(answers(), gone) {
			if say.name == gone.name && change.name == "admit" {
				continue
			}
			t.Run(change.name+"/"+say.name, func(t *testing.T) {
				w := opened(t)
				change.setup(w)
				before, file := w.read(), w.disk.held()
				w.disk.next = func(state conversation.Stored) error {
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
				if errors.Is(say.save, repoport.ErrRegistryUnknown) || say.save != nil && !errors.Is(say.save, repoport.ErrRegistryUnsaved) {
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
					_, err := w.s.CancelTask(background, CancelTaskCommand{
						ID:     "t",
						TurnID: w.turnOf("t"),
					})
					refused(t, err, ErrUnavailable)
					_, err = w.s.AdmitTask(background)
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
	w.disk.next = func(conversation.Stored) error { return unknown }
	_, err := w.s.AdmitTask(background)
	refused(t, err, ErrUnavailable)
	w.admit()
}

func TestASaveThatFoundTheLeaseLostAndMayHaveRenamedIsReadBack(t *testing.T) {
	w := opened(t)
	w.disk.next = func(state conversation.Stored) error {
		w.disk.put(state)
		return errors.Join(unknown, context.Canceled)
	}
	// The caller's cancellation does not stop the read back.
	ctx, cancel := context.WithCancel(background)
	cancel()
	result, err := w.s.AdmitTask(ctx)
	if err != nil || result.Revision != 1 {
		t.Fatal(result, err)
	}
}

// The new state can be read and its directory never syncs: nothing is published
// and nothing starts, in this run or in the one that opens what it left.
func TestAStateThatCannotBeMadeDurableIsNeverPublished(t *testing.T) {
	w := opened(t)
	id := w.admit()
	// A running task: the next run has a reconciliation of it to save.
	w.run(id)
	before := w.read()
	w.disk.unsynced = true
	_, err := w.s.AdmitTask(background)
	refused(t, err, errUnconfirmed)
	if after := w.read(); after.Revision != before.Revision || len(after.Tasks) != 1 || len(w.disk.held().Tasks) != 2 {
		t.Fatalf("%+v %+v", after, w.disk.held())
	}
	_, err = w.s.RemoveTask(background, RemoveTaskCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	})
	refused(t, err, ErrUnavailable)
	_, err = w.s.AdmitTask(background)
	refused(t, err, ErrUnavailable)
	if err := w.s.CloseRegistry(background); err != nil {
		t.Fatal(err)
	}

	// The next run reads the visible state and may not take it either: it has to
	// save its reconciliation, or confirm what it read.
	next := New(w.parts())
	_, err = next.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnconfirmed)
	_, err = next.ReadRegistry(background)
	refused(t, err, ErrUnavailable)
	if w.disk.owned {
		t.Fatal("a refused open kept the ownership")
	}
}

// taskSetup is Computer's answer about the ChatGPT setup, as a test says.
type taskSetup func(context.Context) bool

func (s taskSetup) TaskReady(ctx context.Context) bool {
	return s(ctx)
}
