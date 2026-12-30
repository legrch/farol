package task_test

// The selector uses real Root/Chat/Task owners with existing memory journal and
// net.Pipe Codex doubles. This does not qualify saved settings or native startup.
import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func taskSelectorSetup(t *testing.T, drop bool) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle, *taskfixture.TaskIngress) {
	t.Helper()
	f := taskProfileTestSetup(t, drop)
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	selector, err := newTaskSelector(surface)
	if err != nil {
		t.Fatal(err)
	}
	in := f.input
	h, err := selector.BeginCodex(context.Background(), CodexTaskSource{Selection: in.Selection, Followup: in.Followup, Authority: in.Authority, Delivery: in.Delivery, ChatHandle: in.ChatHandle, Parent: in.Parent})
	if err != nil {
		t.Fatal(err)
	}
	return selector, f, h, surface.handles[h.HandleId]
}

func TestTaskSelectorIndependentIdentityAndExactCompletedFollowup(t *testing.T) {
	s, f, h, g := taskSelectorSetup(t, false)
	ctx := context.Background()
	first := s.turn(t, h.HandleId).Scope
	chat := f.parent.Binding
	if first.OwnerID != f.profile.owner || first.TaskEpoch != 1 || first.SessionID == chat.SessionID || first.TaskID == chat.TaskID || first.ParticipantID == chat.ParticipantID || first.TurnID == chat.TurnID || f.task.Store.Snapshot != nil || f.task.Pipe.Launches.Load() != 0 {
		t.Fatal("coding scope reused Chat authority or selected provider", first)
	}
	created, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "independent coding task"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	f.task.Pipe.Complete("turn-1")
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := f.task.Store.Read(ctx, first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if err != nil {
		t.Fatal(err)
	}
	second := s.turn(t, next.HandleId).Scope
	if first.OwnerID != second.OwnerID || first.SessionID != second.SessionID || first.TaskID != second.TaskID || first.ParticipantID != second.ParticipantID || second.TaskEpoch != 2 || first.TurnID == second.TurnID || next.HandleId == h.HandleId || len(f.profile.ownedClients()) != 1 {
		t.Fatal("follow-up changed original identity/lifetime", second)
	}
	after, err := f.task.Store.Read(ctx, first.TaskID)
	if err != nil || *before != *after || after.Task.Admission.State != task.AdmissionClosed {
		t.Fatal("selection published admission", after, err)
	}
	g2 := s.surface.handles[next.HandleId]
	followed, err := g2.Continue(ctx, "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "same exact provider thread"})
	if err != nil || followed.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || followed.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(followed, err)
	}
	retained, err := g2.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create"})
	if err != nil || !retained.Retained || retained.Text != "retained turn-1" {
		t.Fatal(retained, err)
	}
	if retry, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle); err == nil || retry != nil {
		t.Fatal("old selected scope advanced again")
	}
	if f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 2 || f.task.Pipe.Launches.Load() != 1 {
		t.Fatal("selector substituted a provider lifetime")
	}
}

func TestTaskSelectorRefusesActiveUnknownAndForeignDispatch(t *testing.T) {
	for _, cut := range []string{"active", "unknown", "foreign-dispatch", "foreign-handle", "parent-ended", "host-changed"} {
		t.Run(cut, func(t *testing.T) {
			s, f, h, g := taskSelectorSetup(t, cut == "unknown")
			ctx := context.Background()
			if _, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "one original task"}); err != nil {
				t.Fatal(err)
			}
			if cut != "active" && cut != "unknown" {
				f.task.Pipe.Complete("turn-1")
				if _, err := g.Observe(ctx); err != nil {
					t.Fatal(err)
				}
			}
			dispatch, prior := "create", *h
			switch cut {
			case "foreign-dispatch":
				dispatch = "other"
			case "foreign-handle":
				prior.HandleId = "other"
			case "parent-ended":
				if err := f.chat.end(f.parent); err != nil {
					t.Fatal(err)
				}
			case "host-changed":
				f.task.Authority.ErrorRead = task.ErrIdentity
			}
			routes, owners := f.profile.retained().Routes, f.profile.retained().Tasks
			if next, err := s.ContinueCodex(ctx, prior, dispatch, f.input.ChatHandle); err == nil || next != nil {
				t.Fatal("unqualified scope was advanced", next, err)
			}
			if f.profile.retained().Routes != routes || f.profile.retained().Tasks != owners || len(s.surface.handles) != 1 || f.task.Pipe.Launches.Load() != 1 || f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 1 {
				t.Fatal("refused selection created another route/owner/provider effect")
			}
		})
	}
}

func TestTaskSelectorConcurrentFollowupPublishesOnlyOneAddress(t *testing.T) {
	s, f, h, g := taskSelectorSetup(t, false)
	ctx := context.Background()
	if _, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "completed task"}); err != nil {
		t.Fatal(err)
	}
	f.task.Pipe.Complete("turn-1")
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	results := make(chan bool, 2)
	var work sync.WaitGroup
	for range 2 {
		work.Add(1)
		go func() {
			defer work.Done()
			<-ready
			next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
			results <- next != nil && err == nil
		}()
	}
	close(ready)
	work.Wait()
	count := 0
	for range 2 {
		if <-results {
			count++
		}
	}
	if count != 1 || len(s.surface.handles) != 2 || f.profile.retained().Routes != 2 || f.task.Pipe.Count("turn/start") != 1 {
		t.Fatal("concurrent selection duplicated a facade or started a turn")
	}
}

// The state after parent selection must equal the state the follow-up was
// selected over; a changed or unreadable journal leaves the outcome unknown.
type taskSelectorShiftJournal struct {
	repo.AdmissionJournal
	mode  string
	armed bool
	reads int
	// damaged is sticky, as the real journal's flag for a failed read is.
	damaged bool
}

func (j *taskSelectorShiftJournal) Fenced() bool { return j.damaged || j.AdmissionJournal.Fenced() }

func (j *taskSelectorShiftJournal) Unreadable() bool { return j.damaged }

func (j *taskSelectorShiftJournal) Read(ctx context.Context, id string) (*repo.Snapshot, error) {
	if j.damaged {
		return nil, task.ErrUnknown
	}
	out, err := j.AdmissionJournal.Read(ctx, id)
	if !j.armed || out == nil {
		return out, err
	}
	if j.reads++; j.reads == 2 {
		if j.mode == "unreadable" {
			j.damaged = true
			return nil, task.ErrUnknown
		}
		changed := *out
		changed.Revision++
		return &changed, nil
	}
	return out, err
}

// taskSelectorCompleted completes one task selected over the journal double.
func taskSelectorCompleted(t *testing.T, mode string) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle, *taskSelectorShiftJournal) {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	journal := &taskSelectorShiftJournal{AdmissionJournal: f.task.Store, mode: mode}
	f.profile.journal.Journal = journal
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newTaskSelector(surface)
	if err != nil {
		t.Fatal(err)
	}
	in := f.input
	h, err := s.BeginCodex(ctx, CodexTaskSource{Selection: in.Selection, Followup: in.Followup, Authority: in.Authority, ChatHandle: in.ChatHandle, Parent: in.Parent})
	if err != nil {
		t.Fatal(err)
	}
	g := surface.handles[h.HandleId]
	if _, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "completed task"}); err != nil {
		t.Fatal(err)
	}
	f.task.Pipe.Complete("turn-1")
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	return s, f, h, journal
}

// taskSelectorShifted completes one task and fails its follow-up on the second
// completed read, the one taken after parent selection.
func taskSelectorShifted(t *testing.T, mode string) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle) {
	t.Helper()
	s, f, h, journal := taskSelectorCompleted(t, mode)
	ctx, in := context.Background(), f.input
	journal.armed = true
	next, err := s.ContinueCodex(ctx, *h, "create", in.ChatHandle)
	var failure *taskfixture.TaskRuntimeFailure
	if next != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN" || journal.reads != 2 {
		t.Fatal("moved state published a follow-up", next, err, journal.reads)
	}
	if len(s.surface.handles) != 1 || s.surface.handles[h.HandleId] == nil {
		t.Fatal("provisional facade became visible")
	}
	journal.armed = false
	return s, f, h
}

// taskSelectorReselect advances the original address, which the failed
// follow-up did not consume, and then does.
func taskSelectorReselect(t *testing.T, s *TaskSelector, f *taskProfileTestFixture, h *wire.TaskHandle) *taskfixture.TaskIngress {
	t.Helper()
	ctx := context.Background()
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if err != nil || next == nil {
		t.Fatal("failed follow-up consumed the original address", err)
	}
	if again, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle); err == nil || again != nil {
		t.Fatal("successful follow-up did not consume the original address")
	}
	if len(s.surface.handles) != 2 || s.surface.handles[next.HandleId] == nil {
		t.Fatal("reselection did not publish its own facade")
	}
	return s.surface.handles[next.HandleId]
}

func TestTaskSelectorFollowupOverAChangedJournalMaySelectAgain(t *testing.T) {
	s, f, h := taskSelectorShifted(t, "changed")
	g := taskSelectorReselect(t, s, f, h)
	followed, err := g.Continue(context.Background(), "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "reselected follow-up"})
	if err != nil || followed.Receipt.State != controlct.Known || followed.Receipt.Reference.ThreadID != "thread-exact" || followed.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal("reselected address is unusable", followed, err)
	}
	if f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 2 {
		t.Fatal("reselected follow-up did not send exactly once", f.task.Pipe.Methods())
	}
}

// A failure first met during the provisional selection leaves that follow-up
// unknown. It is sticky, so the next one is refused before anything is read,
// issued, opened or sent.
func TestTaskSelectorFollowupOverAnUnreadableJournalRefusesTheNextAddress(t *testing.T) {
	s, f, h := taskSelectorShifted(t, "unreadable")
	facades := len(s.surface.handles)
	before, routes, clients := f.task.Pipe.Methods(), f.profile.retained().Routes, len(f.profile.ownedClients())
	next, err := s.ContinueCodex(context.Background(), *h, "create", f.input.ChatHandle)
	if next != nil {
		t.Fatal("address over an unreadable journal", next)
	}
	runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if len(s.surface.handles) != facades || f.profile.retained().Routes != routes || len(f.profile.ownedClients()) != clients || !slices.Equal(before, f.task.Pipe.Methods()) {
		t.Fatal("refused follow-up registered or sent something", f.task.Pipe.Methods())
	}
}

// Damage already known is refused as unavailable through the composed selector,
// not reported as an unknown outcome of a selection that never started.
func TestTaskSelectorFollowupOverAKnownUnreadableJournalSelectsNothing(t *testing.T) {
	s, f, h, journal := taskSelectorCompleted(t, "")
	ctx := context.Background()
	journal.damaged = true
	before, routes := f.task.Pipe.Methods(), f.profile.retained().Routes
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if next != nil {
		t.Fatal("address over an unreadable journal", next)
	}
	runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if len(s.surface.handles) != 1 || f.profile.retained().Routes != routes || len(f.profile.ownedClients()) != 1 || !slices.Equal(before, f.task.Pipe.Methods()) {
		t.Fatal("refused follow-up registered or sent something", f.task.Pipe.Methods())
	}
}

// TaskSelector drives the composed selector with plain arguments, beside the
// surface it selects into.
type TaskSelector struct {
	surface   *TaskSurface
	selector  *profile.Selector
	published sync.Map
}

func newTaskSelector(surface *TaskSurface) (*TaskSelector, error) {
	addresses, err := delegation.NewSelector(surface.Surface, surface.profile.TaskProfile, surface.profile.lifetime)
	if err != nil {
		return nil, err
	}
	s := &TaskSelector{surface: surface}
	// Observe only the turns whose addresses were published.
	s.selector, err = profile.NewSelector(surface.profile.lifetime, profile.SelectorDependencies{
		Gate: &sync.Mutex{}, NewID: envelope.NewID, ValidID: envelope.ValidID,
		Surface: func(ctx context.Context, turn capability.ProfileTurn, confirm func() error) (string, error) {
			id, err := addresses.Handle(ctx, turn, confirm)
			if err == nil {
				s.published.Store(id, turn)
			}
			return id, err
		},
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *TaskSelector) turn(t *testing.T, id string) capability.ProfileTurn {
	t.Helper()
	turn, ok := s.published.Load(id)
	if !ok || s.surface.handles[id] == nil {
		t.Fatal("address has no selected facade", id)
	}
	return turn.(capability.ProfileTurn)
}

func taskSelectorHandle(out *profile.BeginResult, err error) (*wire.TaskHandle, error) {
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: out.HandleID}, nil
}

// CodexTaskSource comes from trusted current host/settings composition. It has
// no caller-selected coding Task identity or epoch.
type CodexTaskSource struct {
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Authority  peer.Authority
	Delivery   peer.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

type fixturePublication struct {
	selected  client.ProfileSelection
	authority func() (client.ProfileAuthority, error)
}

func (f fixturePublication) Follow(context.Context, func(context.Context) error) (client.ProfileSelection, func() (client.ProfileAuthority, error), error) {
	return f.selected, f.authority, nil
}

func (s *TaskSelector) start(source fixturePublication, delivery peer.Delivery) profile.Start {
	p := s.surface.profile
	return profile.Start{Selector: s.selector, Source: source, Delivery: delivery, Origin: codex.ProfileOrigin{OwnerID: p.owner, ProfileID: p.peer.ProfileId, BackendGeneration: p.peer.BackendGeneration}}
}

func (s *TaskSelector) BeginCodex(ctx context.Context, source CodexTaskSource) (*wire.TaskHandle, error) {
	selected := codexclient.ProfileSelection{Selection: source.Selection, Followup: source.Followup}
	start := s.start(fixturePublication{selected, func() (client.ProfileAuthority, error) { return source.Authority, nil }}, source.Delivery)
	return taskSelectorHandle(start.Begin(ctx, profile.BeginCommand{ChatHandle: source.ChatHandle, Parent: task.Parent(source.Parent)}))
}

func (s *TaskSelector) ContinueCodex(ctx context.Context, prior wire.TaskHandle, dispatchID, chatHandle string) (*wire.TaskHandle, error) {
	next, err := s.selector.Continue(ctx, profile.ContinueCommand{HandleID: prior.HandleId, DispatchID: dispatchID, ChatHandle: chatHandle})
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: next.HandleID}, nil
}

// Root source composition with the actual Chat/Task owners and Codex adapter.
// Settings, physical host, journal and provider remain labelled CPU doubles.
type taskSourceTestCurrent struct {
	mu       sync.Mutex
	snapshot codexclient.AuthoritySnapshot
}

func (c *taskSourceTestCurrent) read(context.Context) (codexclient.AuthoritySnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot, nil
}

func (c *taskSourceTestCurrent) withdraw() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snapshot.Approved = false
}

func taskSourceSetup(t *testing.T) (*TaskSelector, *taskProfileTestFixture, CurrentCodexTaskSource, *taskSourceTestCurrent) {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	selector, err := newTaskSelector(surface)
	if err != nil {
		t.Fatal(err)
	}
	x := f.input.Selection
	snap := codexclient.AuthoritySnapshot{
		State: codexclient.AuthorityReady, Selection: x,
		HostGeneration: 3, ComputerGeneration: 7, GrantHostGeneration: 3, GrantComputerGeneration: 7,
		Approved: true, Access: codexclient.WorkspaceWrite,
		VerifiedWorkspaceID: x.Binding.WorkspaceID, VerifiedComputerGeneration: 7,
		Handoff: codexclient.HandoffQualification{ExecutablePath: x.ExecutablePath,
			ExecutableSHA256: x.ExecutableSHA256, Protocol: x.Protocol, SchemaSHA256: x.SchemaSHA256,
			HostGeneration: 3, ProjectBoundCreateStatus: true}, Followup: f.input.Followup,
	}
	current := &taskSourceTestCurrent{snapshot: snap}
	input := CurrentCodexTaskSource{Authority: codexclient.SelectionAuthorityOptions{
		Selected: snap, ReadCurrent: current.read, Verifier: f.task.Pipe,
		Now: func() time.Time { return x.GrantedAt.Add(time.Minute) },
	}, ChatHandle: f.input.ChatHandle, Parent: f.input.Parent}
	return selector, f, input, current
}

func TestCurrentCodexSourceRetainsAuthorityAcrossSameChatFollowup(t *testing.T) {
	s, f, input, current := taskSourceSetup(t)
	ctx := context.Background()
	h, err := s.BeginCurrentCodex(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if f.task.Pipe.Launches.Load() != 0 || f.task.Store.Snapshot != nil {
		t.Fatal("source selection caused an effect")
	}
	first := s.surface.handles[h.HandleId]
	created, err := first.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "actual current authority"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	f.task.Pipe.Complete("turn-1")
	if _, err := first.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	f.chat.finish(t, f.parent)
	nextChat := chatComputerInput(true)
	nextChat.PreviousHandle = &f.parent.ID
	parent := f.chat.start(t, "next-parent", nextChat)
	next, err := s.ContinueCodex(ctx, *h, "create", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	original := s.turn(t, h.HandleId).Authority.(*profile.Source)
	renewed := s.turn(t, next.HandleId).Authority.(*profile.Source)
	originalGrant, originalParent := original.Joined()
	renewedGrant, renewedParent := renewed.Joined()
	if original == renewed || originalGrant != renewedGrant || originalParent == renewedParent {
		t.Fatal("follow-up replaced grant authority or retained stale parent peer")
	}
	second := s.surface.handles[next.HandleId]
	continued, err := second.Continue(ctx, "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "same coding thread"})
	if err != nil || continued.Receipt.State != controlct.Known || continued.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || continued.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(continued, err)
	}
	if f.task.Pipe.Launches.Load() != 1 || f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 2 {
		t.Fatal("provider lifetime replaced")
	}
	prior, err := second.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create"})
	if err != nil || !prior.Retained || prior.Text != "retained turn-1" {
		t.Fatal(prior, err)
	}
	// Both facades still read the same live authority; a fresh parent must not
	// turn immutable selection evidence into a new permission after withdrawal.
	current.withdraw()
	if err := renewed.Recheck(ctx, input.Authority.Selected.Selection.Binding); err == nil {
		t.Fatal("new turn lost current authority")
	}
	if err := original.Recheck(ctx, input.Authority.Selected.Selection.Binding); err == nil {
		t.Fatal("original client grant remained cached")
	}
}

func TestCurrentCodexSourceRechecksGrantAndParentAfterProviderWait(t *testing.T) {
	for _, cut := range []string{"settings", "parent"} {
		t.Run(cut, func(t *testing.T) {
			s, f, input, current := taskSourceSetup(t)
			ctx := context.Background()
			h, err := s.BeginCurrentCodex(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			var catalogues atomic.Int32
			var cutReached atomic.Bool
			f.task.Pipe.Notifications = func(req taskfixture.TaskIngressTestRPC) [][]byte {
				if req.Method == "model/list" && catalogues.Add(1) == 2 {
					if cut == "settings" {
						current.withdraw()
					} else if err := f.chat.end(f.parent); err != nil {
						t.Error(err)
					}
					cutReached.Store(true)
				}
				return nil
			}
			out, err := s.surface.handles[h.HandleId].Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "must not send after withdrawal"})
			if !cutReached.Load() || (err == nil && out != nil && out.Receipt.State == controlct.Known) || f.task.Pipe.Count("thread/start") != 0 || f.task.Pipe.Count("turn/start") != 0 {
				t.Fatal("withdrawn current source sent", out, err, catalogues.Load())
			}
		})
	}
}

func TestCurrentCodexSourceMissingWitnessCannotSelectOwner(t *testing.T) {
	s, f, input, _ := taskSourceSetup(t)
	input.Authority.Selected.Handoff = codexclient.HandoffQualification{}
	if h, err := s.BeginCurrentCodex(context.Background(), input); err == nil || h != nil {
		t.Fatal("missing handoff witness selected")
	}
	if f.profile.retained().Tasks != 0 || len(s.surface.handles) != 0 || f.task.Pipe.Launches.Load() != 0 || f.task.Store.Snapshot != nil {
		t.Fatal("unqualified source acquired owner or effect")
	}
}

// CurrentCodexTaskSource is trusted Root composition, not a renderer or wire
// grant. Its current reader must read the actual settings owner on every call.
type CurrentCodexTaskSource struct {
	Authority  codexclient.SelectionAuthorityOptions
	Delivery   peer.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

func (s *TaskSelector) BeginCurrentCodex(ctx context.Context, input CurrentCodexTaskSource) (*wire.TaskHandle, error) {
	selection, authority := codexclient.ProfileCurrent(input.Authority)
	start := s.start(fixturePublication{selection, authority}, input.Delivery)
	return taskSelectorHandle(start.Begin(ctx, profile.BeginCommand{ChatHandle: input.ChatHandle, Parent: task.Parent(input.Parent)}))
}
