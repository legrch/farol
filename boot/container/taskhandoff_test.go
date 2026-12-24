package container

// The handoff and the selected read composed as a launch composes them, over one
// admitted connector slot. The profile's journal, the Codex, the scratch and the
// connector's endpoint are controlled in-memory boundaries: nothing here
// qualifies a native directory, an account or a provider.
import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	storeport "github.com/legrch/farol/modules/task/app/ports/store"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	handoffdesktop "github.com/legrch/farol/modules/task/desktop/handoff"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/desktop"
)

// runEvents is the order in which the end of a run did things.
type runEvents struct {
	mu   sync.Mutex
	seen []string
}

func (e *runEvents) add(event string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, event)
}

func (e *runEvents) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.seen)
}

// handoffScratch is the one scratch of the run, under the identity the scripted
// provider accepts.
type handoffScratch struct {
	path   string
	events *runEvents
	opens  atomic.Int32
	mu     sync.Mutex
	closed []storeport.SelectedJoins
}

func (s *handoffScratch) Open(context.Context) (storeport.SelectedScratch, error) {
	s.opens.Add(1)
	return storeport.SelectedScratch{Path: s.path, Device: 7, Inode: 4}, nil
}

func (s *handoffScratch) Close(_ context.Context, joins storeport.SelectedJoins) error {
	s.events.add("scratch released")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, joins)
	return nil
}

func (s *handoffScratch) releases() []storeport.SelectedJoins {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.closed)
}

// heldListJournal holds a list of the journal until it is let go.
type heldListJournal struct {
	repo.AdmissionJournal
	events           *runEvents
	entered, release chan struct{}
}

func (j *heldListJournal) List(context.Context) ([]repo.ProfileTask, error) {
	if j.entered != nil {
		close(j.entered)
		<-j.release
		j.events.add("call released")
	}
	return nil, nil
}

type handoffRun struct {
	run       *nativeRuntime
	source    *taskReadSourceFixture
	endpoint  *connectorEndpointFixture
	call      func(string, json.RawMessage) wire.Outcome
	events    *runEvents
	journal   *heldListJournal
	directory *handoffScratch
	openings  atomic.Int32
	// ending runs inside the end of the lifetime.
	ending func()
	// opening, when set, answers instead of the one profile.
	opening error
}

// composeHandoff composes the read and the handoff through the task area, over
// the slot of one connector.
func composeHandoff(t *testing.T, prepare func(*handoffRun)) *handoffRun {
	t.Helper()
	h := &handoffRun{events: &runEvents{}}
	_, f, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		profile := f.publication.f.profile
		h.source = f
		h.journal = &heldListJournal{AdmissionJournal: profile.journal.Journal, events: h.events}
		profile.journal.Journal = h.journal
		closeJournal := profile.journal.Retire
		profile.journal.Retire = func() error {
			h.events.add("lifetime ended")
			if h.ending != nil {
				h.ending()
			}
			return closeJournal()
		}
		h.directory = &handoffScratch{path: f.input.ScratchRoot, events: h.events}
		h.run = &nativeRuntime{owners: owners{ingress: s.root, conversations: profile.chat}, lifetime: desktop.NewLifetime(context.Background())}
		area := &taskArea{lifetime: context.Background(), owned: &h.run.owners}
		area.codex.Get(func() taskCodex {
			return taskCodex{codexclient.ProfileRead{HostID: "codex", Verifier: f.verifier, Now: f.input.Now},
				&codexclient.Native{Verifier: f.verifier, Clients: profile.clients}}
		})
		area.shared.Get(func() *handoffdesktop.Shared[*TaskProfile] {
			return handoffdesktop.NewShared(h.directory, func() (*TaskProfile, error) {
				h.openings.Add(1)
				if h.opening != nil {
					return nil, h.opening
				}
				return profile, nil
			})
		})
		if prepare != nil {
			prepare(h)
		}
		area.compose(h.run, delegation.ReadLaunch{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: delegation.HandoffRights{See: true, Control: true}})
	})
	h.source, h.endpoint = f, endpoint
	h.call = selectedReadTransport(t, endpoint)
	t.Cleanup(func() { _ = h.run.closeCodexRead() })
	return h
}

func (h *handoffRun) read() wire.Outcome {
	return h.call(selectedCodexReadMethod, json.RawMessage(`{}`))
}

func (h *handoffRun) list() wire.Outcome {
	return h.call("task.handoff.list", json.RawMessage(`{}`))
}

// closing ends the read and the handoff as a retirement does.
func (h *handoffRun) closing() <-chan error {
	done := make(chan error, 1)
	go func() { done <- h.run.closeCodexRead() }()
	return done
}

func reached(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("never reached: " + what)
	}
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the run did not end its read and handoff")
		return nil
	}
}

// A create is admitted by a write lease of the slot. One that has none is
// refused before anything is opened, while the same slot still answers reads.
func TestTaskHandoffCreateNeedsTheWriteCapabilityOfTheSlot(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) {
		store := h.source.publication.store
		store.approval.Capabilities = slices.DeleteFunc(slices.Clone(store.approval.Capabilities),
			func(c authority.Capability) bool { return c == authority.WorkspaceWrite })
	})
	body, err := json.Marshal(wire.TaskHandoffCreate{ProjectId: "saved-project", ExpectedRevision: "0000000000000000000000000000000000000000", Message: "goal", DeadlineMillis: "5000"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.endpoint.methods["task.handoff.create"].Handle(context.Background(), desktop.Request{OperationID: "operation-1", Body: body})
	if err != nil || out.Status != "unavailable" || out.Code != task.ErrUnavailable.Error() || h.openings.Load() != 0 {
		t.Fatal("a create went past a slot that may not write", out, err, h.openings.Load())
	}
	if listed := h.list(); listed.Status != "ok" || h.openings.Load() != 1 {
		t.Fatal("the slot did not answer a read", listed)
	}
}

// The read and the handoff use one lifetime and one scratch. Ending the run ends
// the lifetime under a read that is still in flight, joins it, and only then
// releases the scratch, once.
func TestTaskHandoffAndSelectedReadEndTogether(t *testing.T) {
	for name, clientFails := range map[string]bool{"clean": false, "a client that does not close": true} {
		t.Run(name, func(t *testing.T) {
			h := composeHandoff(t, func(h *handoffRun) {
				if !clientFails {
					return
				}
				profile := h.source.publication.f.profile
				pipe := h.source.publication.f.task.pipe
				profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
					x := selected.Selection
					return codexclient.New(codexclient.Options{Selection: x, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: taskProfileUnclosedBoundary{pipe},
						Now: func() time.Time { return x.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
				}
			})
			if read, listed := h.read(), h.list(); read.Status != "ok" || listed.Status != "ok" {
				t.Fatal("the read and the handoff did not both open", read, listed)
			}
			if h.openings.Load() != 1 || h.directory.opens.Load() != 1 {
				t.Fatal("the journal or the scratch was opened twice", h.openings.Load(), h.directory.opens.Load())
			}
			h.journal.entered, h.journal.release = make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(h.journal.release) }) }
			defer release()
			lifetime := make(chan struct{})
			h.ending = func() { close(lifetime) }
			inFlight := make(chan wire.Outcome, 1)
			go func() { inFlight <- h.list() }()
			reached(t, "the call in flight", h.journal.entered)
			done := h.closing()
			reached(t, "the end of the lifetime, with a read in flight", lifetime)
			select {
			case err := <-done:
				t.Fatal("ended without the call in flight", err)
			case <-time.After(100 * time.Millisecond):
			}
			release()
			err := ended(t, done)
			<-inFlight
			if clientFails != errors.Is(err, task.ErrUnknown) || !clientFails && err != nil {
				t.Fatal("the end of the client was not told", err)
			}
			if got := h.events.all(); !slices.Equal(got, []string{"lifetime ended", "call released", "scratch released"}) {
				t.Fatal("out of order", got)
			}
			joins := storeport.SelectedJoins{OriginalClientExit: !clientFails, ReadHandlersDrained: true}
			if got := h.directory.releases(); !slices.Equal(got, []storeport.SelectedJoins{joins}) {
				t.Fatal("scratch", got)
			}
			if listed, read := h.list(), h.read(); listed.Status == "ok" || read.Status == "ok" || h.openings.Load() != 1 {
				t.Fatal("answered after the end", listed, read)
			}
		})
	}
}

// A first selected read that arrives while the run ends the shared lifetime is
// refused without a trace.
func TestTaskSelectedReadDuringTheEndOfTheHandoffLeavesNothing(t *testing.T) {
	h := composeHandoff(t, nil)
	if listed := h.list(); listed.Status != "ok" {
		t.Fatal(listed)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	h.ending = func() { close(entered); <-release }
	done := h.closing()
	reached(t, "the end of the lifetime", entered)
	read := h.read()
	close(release)
	if err := ended(t, done); err != nil {
		t.Fatal("a late first read spoiled the end of the run", err)
	}
	if read.Status == "ok" || h.source.factories.Load() != 0 {
		t.Fatal("a read opened over an ending lifetime", read)
	}
}

// What the handoff alone knows about its end reaches the caller of the run.
func TestTaskHandoffUnknownOpeningReachesTheEndOfTheRun(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) {
		h.opening = &delegation.Failure{Code: "TASK_RUNTIME_OUTCOME_UNKNOWN"}
	})
	if listed := h.list(); listed.Status != "unknown" || listed.Code == nil || *listed.Code != task.ErrUnknown.Error() {
		t.Fatal("an unknown opening was told as a plain refusal", listed)
	}
	if err := ended(t, h.closing()); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("the unknown opening was lost", err)
	}
}
