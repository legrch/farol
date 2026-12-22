package registry

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

var background = context.Background()

// disk stands for the repository. It keeps the last state a save really wrote.
type disk struct {
	mu    sync.Mutex
	state registry.Stored
	found bool
	// saves and loads count the calls; nothing else may touch the disk.
	saves, loads int
	// next, if set, answers the next save instead of writing.
	next func(registry.Stored) error
	// after, if set, is what every later load answers.
	after func() (registry.Stored, bool, error)
	// during runs inside every save, before it writes.
	during func()
}

var _ repo.Registry = (*disk)(nil)

func (d *disk) Load(context.Context) (registry.Stored, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.loads++
	if d.after != nil {
		return d.after()
	}
	return clone(d.state), d.found, nil
}

func (d *disk) Save(ctx context.Context, state registry.Stored, _ time.Time, hold repo.Hold) error {
	d.mu.Lock()
	d.saves++
	during, next := d.during, d.next
	d.next = nil
	d.mu.Unlock()
	if during != nil {
		during()
	}
	if hold != nil {
		if err := hold.Verify(); err != nil {
			return errors.Join(repo.ErrRegistryUnsaved, err)
		}
	}
	if next != nil {
		return next(clone(state))
	}
	d.put(state)
	return nil
}

func (d *disk) put(state registry.Stored) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state, d.found = clone(state), true
}

func (d *disk) held() registry.Stored {
	d.mu.Lock()
	defer d.mu.Unlock()
	return clone(d.state)
}

func clone(state registry.Stored) registry.Stored {
	state.Tasks = slices.Clone(state.Tasks)
	return state
}

// leases stands for the lease port: one holder at a time, as the kernel lock.
type leases struct {
	mu    sync.Mutex
	taken bool
	// count is how many holds were given.
	count             int
	busy, lost        bool
	failure, released error
	// acquiring runs before every acquisition.
	acquiring func()
}

var _ client.Lease = (*leases)(nil)

func (l *leases) Acquire(context.Context) (client.Hold, bool, error) {
	if l.acquiring != nil {
		l.acquiring()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure != nil {
		return nil, false, l.failure
	}
	if l.busy || l.taken {
		return nil, true, nil
	}
	l.taken = true
	l.count++
	return hold{l}, false, nil
}

func (l *leases) holding() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.taken
}

type hold struct{ l *leases }

func (h hold) Verify() error {
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	if h.l.lost || !h.l.taken {
		return client.ErrLeaseLost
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

func (c *counter) New() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return "", c.failure
	}
	c.made++
	return "id-" + strconv.Itoa(c.made), nil
}

type lines struct{ all []string }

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
	w := &world{t: t, disk: &disk{}, lease: &leases{}, ids: &counter{}, log: &lines{}}
	w.s = New(w.parts())
	return w
}

func (w *world) parts() Dependencies {
	return Dependencies{
		Repository: w.disk, Lease: w.lease, Clock: fixed{}, IDs: w.ids, Log: w.log,
		Gate: &sync.Mutex{},
	}
}

func opened(t *testing.T) *world {
	t.Helper()
	w := fresh(t)
	if _, err := w.s.Open(background, OpenCommand{}); err != nil {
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

// thread admits the task of a host thread, "t" unless named.
func (w *world) thread(id string) {
	w.t.Helper()
	must[*AdmitResult](w.t)(w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: id}))
}

func (w *world) begin(id string, epoch uint64) {
	w.t.Helper()
	must[*BeginResult](w.t)(w.s.Begin(background, BeginCommand{ID: id, Epoch: epoch}))
}

func (w *world) launch(id string, epoch uint64) {
	w.t.Helper()
	must[*LaunchResult](w.t)(w.s.Launch(background, LaunchCommand{ID: id, Epoch: epoch}))
}

func (w *world) settle(id string, epoch uint64, result registry.TurnResult) {
	w.t.Helper()
	must[*SettleResult](w.t)(w.s.Settle(background, SettleCommand{ID: id, Epoch: epoch, Result: result}))
}

func (w *world) ticket(id string, epoch uint64) string {
	w.t.Helper()
	return must[*CancelResult](w.t)(w.s.Cancel(background, CancelCommand{ID: id, Epoch: epoch})).Ticket
}

func (w *world) cancelled(ticket string, epoch uint64, result registry.CancelResult) error {
	_, err := w.s.Cancelled(background, CancelledCommand{Ticket: ticket, Epoch: epoch, Result: result})
	return err
}

func (w *world) read() State {
	w.t.Helper()
	return must[*ReadResult](w.t)(w.s.Read(background, ReadQuery{})).State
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

func (w *world) lifecycle(id string, want registry.Lifecycle) {
	w.t.Helper()
	if got := w.task(id).Lifecycle; got != want {
		w.t.Fatalf("lifecycle %q, want %q", got, want)
	}
}

func TestNothingIsTouchedOrAnsweredBeforeOpen(t *testing.T) {
	w := fresh(t)
	on, label := true, "label"
	calls := map[string]func() error{
		"read":   func() error { _, err := w.s.Read(background, ReadQuery{}); return err },
		"admit":  func() error { _, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner}); return err },
		"begin":  func() error { _, err := w.s.Begin(background, BeginCommand{ID: "t", Epoch: 1}); return err },
		"launch": func() error { _, err := w.s.Launch(background, LaunchCommand{ID: "t", Epoch: 1}); return err },
		"settle": func() error {
			_, err := w.s.Settle(background, SettleCommand{ID: "t", Epoch: 1, Result: registry.TurnCompleted})
			return err
		},
		"cancel":    func() error { _, err := w.s.Cancel(background, CancelCommand{ID: "t"}); return err },
		"cancelled": func() error { return w.cancelled("ticket", 1, registry.CancelConfirmed) },
		"window": func() error {
			_, err := w.s.Observe(background, ObserveCommand{ID: "t", Opened: &on})
			return err
		},
		"agent start": func() error {
			_, err := w.s.Observe(background, ObserveCommand{ID: "t", AgentStart: &registry.AgentSummary{}})
			return err
		},
		"edit":  func() error { _, err := w.s.Edit(background, EditCommand{ID: "t", Label: &label}); return err },
		"close": func() error { _, err := w.s.Close(background, CloseCommand{ID: "t"}); return err },
		"drain": func() error { _, err := w.s.Drain(background, DrainCommand{}); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if w.disk.saves != 0 || w.disk.loads != 0 || w.lease.count != 0 || w.ids.made != 0 {
		t.Fatal(w.disk.saves, w.disk.loads, w.lease.count, w.ids.made)
	}
}

func TestEveryAnswerCarriesTheStoredAddress(t *testing.T) {
	w := opened(t)
	w.thread("t")
	url := "https://chatgpt.com/c/1"
	seen := must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: "t", Conversation: &url}))
	if seen.Task == nil || seen.Task.ConversationURL != url || w.task("t").ConversationURL != url ||
		w.disk.held().Tasks[0].ConversationURL != url {
		t.Fatalf("%+v", seen)
	}
}
