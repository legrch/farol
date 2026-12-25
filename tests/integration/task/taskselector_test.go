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

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func taskSelectorSetup(t *testing.T, drop bool) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle, *TaskIngress) {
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

// taskSelectorTurns is what each issued address was selected over.
func taskSelectorTurns(t *testing.T, s *TaskSelector) map[string]profile.RetainedSelection {
	t.Helper()
	out, err := s.selector.Turns(context.Background(), profile.TurnsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Turns
}

func TestTaskSelectorIndependentIdentityAndExactCompletedFollowup(t *testing.T) {
	s, f, h, g := taskSelectorSetup(t, false)
	ctx := context.Background()
	first := taskSelectorTurns(t, s)[h.HandleId].Turn.Scope
	chat := f.parent.Binding
	if first.OwnerID != f.profile.owner || first.TaskEpoch != 1 || first.SessionID == chat.SessionID || first.TaskID == chat.TaskID || first.ParticipantID == chat.ParticipantID || first.TurnID == chat.TurnID || f.task.store.snapshot != nil || f.task.pipe.launches.Load() != 0 {
		t.Fatal("coding scope reused Chat authority or selected provider", first)
	}
	created, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "independent coding task"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	f.task.pipe.complete("turn-1")
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := f.task.store.Read(ctx, first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if err != nil {
		t.Fatal(err)
	}
	second := taskSelectorTurns(t, s)[next.HandleId].Turn.Scope
	if first.OwnerID != second.OwnerID || first.SessionID != second.SessionID || first.TaskID != second.TaskID || first.ParticipantID != second.ParticipantID || second.TaskEpoch != 2 || first.TurnID == second.TurnID || next.HandleId == h.HandleId || len(f.profile.ownedClients()) != 1 {
		t.Fatal("follow-up changed original identity/lifetime", second)
	}
	after, err := f.task.store.Read(ctx, first.TaskID)
	if err != nil || *before != *after || after.Task.Admission.State != task.AdmissionClosed {
		t.Fatal("selection published admission", after, err)
	}
	g2 := s.surface.handles[next.HandleId]
	followed, err := g2.Continue(ctx, "follow", TaskIngressContinueRequest{DispatchID: "create", Message: "same exact provider thread"})
	if err != nil || followed.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || followed.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(followed, err)
	}
	retained, err := g2.Result(ctx, TaskIngressDispatchRequest{DispatchID: "create"})
	if err != nil || !retained.Retained || retained.Text != "retained turn-1" {
		t.Fatal(retained, err)
	}
	if retry, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle); err == nil || retry != nil {
		t.Fatal("old selected scope advanced again")
	}
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 2 || f.task.pipe.launches.Load() != 1 {
		t.Fatal("selector substituted a provider lifetime")
	}
}

func TestTaskSelectorRefusesActiveUnknownAndForeignDispatch(t *testing.T) {
	for _, cut := range []string{"active", "unknown", "foreign-dispatch", "foreign-handle", "parent-cancelled", "host-changed"} {
		t.Run(cut, func(t *testing.T) {
			s, f, h, g := taskSelectorSetup(t, cut == "unknown")
			ctx := context.Background()
			if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "one original task"}); err != nil {
				t.Fatal(err)
			}
			if cut != "active" && cut != "unknown" {
				f.task.pipe.complete("turn-1")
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
			case "parent-cancelled":
				if err := f.parent.Conversation.Cancel(ctx); err != nil {
					t.Fatal(err)
				}
			case "host-changed":
				f.task.authority.errorRead = task.ErrIdentity
			}
			routes, owners := f.profile.retained().Routes, f.profile.retained().Tasks
			if next, err := s.ContinueCodex(ctx, prior, dispatch, f.input.ChatHandle); err == nil || next != nil {
				t.Fatal("unqualified scope was advanced", next, err)
			}
			if f.profile.retained().Routes != routes || f.profile.retained().Tasks != owners || len(taskSelectorTurns(t, s)) != 1 || f.task.pipe.launches.Load() != 1 || f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 {
				t.Fatal("refused selection created another route/owner/provider effect")
			}
		})
	}
}

func TestTaskSelectorConcurrentFollowupPublishesOnlyOneAddress(t *testing.T) {
	s, f, h, g := taskSelectorSetup(t, false)
	ctx := context.Background()
	if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "completed task"}); err != nil {
		t.Fatal(err)
	}
	f.task.pipe.complete("turn-1")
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
	if count != 1 || len(taskSelectorTurns(t, s)) != 2 || f.profile.retained().Routes != 2 || f.task.pipe.count("turn/start") != 1 {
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
	journal := &taskSelectorShiftJournal{AdmissionJournal: f.task.store, mode: mode}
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
	if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "completed task"}); err != nil {
		t.Fatal(err)
	}
	f.task.pipe.complete("turn-1")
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
	var failure *TaskRuntimeFailure
	if next != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN" || journal.reads != 2 {
		t.Fatal("moved state published a follow-up", next, err, journal.reads)
	}
	if len(taskSelectorTurns(t, s)) != 1 {
		t.Fatal("observation returned an address that was never issued")
	}
	journal.armed = false
	return s, f, h
}

// taskSelectorReselect advances the original address, which the failed
// follow-up did not consume, and then does.
func taskSelectorReselect(t *testing.T, s *TaskSelector, f *taskProfileTestFixture, h *wire.TaskHandle) *TaskIngress {
	t.Helper()
	ctx := context.Background()
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if err != nil || next == nil {
		t.Fatal("failed follow-up consumed the original address", err)
	}
	if again, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle); err == nil || again != nil {
		t.Fatal("successful follow-up did not consume the original address")
	}
	if len(taskSelectorTurns(t, s)) != 2 {
		t.Fatal("issued follow-up not observed")
	}
	return s.surface.handles[next.HandleId]
}

func TestTaskSelectorFollowupOverAChangedJournalMaySelectAgain(t *testing.T) {
	s, f, h := taskSelectorShifted(t, "changed")
	g := taskSelectorReselect(t, s, f, h)
	followed, err := g.Continue(context.Background(), "follow", TaskIngressContinueRequest{DispatchID: "create", Message: "reselected follow-up"})
	if err != nil || followed.Receipt.State != controlct.Known || followed.Receipt.Reference.ThreadID != "thread-exact" || followed.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal("reselected address is unusable", followed, err)
	}
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 2 {
		t.Fatal("reselected follow-up did not send exactly once", f.task.pipe.methods())
	}
}

// A failure first met during the provisional selection leaves that follow-up
// unknown. It is sticky, so the next one is refused before anything is read,
// issued, opened or sent.
func TestTaskSelectorFollowupOverAnUnreadableJournalRefusesTheNextAddress(t *testing.T) {
	s, f, h := taskSelectorShifted(t, "unreadable")
	before, routes, clients := f.task.pipe.methods(), f.profile.retained().Routes, len(f.profile.ownedClients())
	next, err := s.ContinueCodex(context.Background(), *h, "create", f.input.ChatHandle)
	if next != nil {
		t.Fatal("address over an unreadable journal", next)
	}
	runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if len(taskSelectorTurns(t, s)) != 1 || f.profile.retained().Routes != routes || len(f.profile.ownedClients()) != clients || !slices.Equal(before, f.task.pipe.methods()) {
		t.Fatal("refused follow-up registered or sent something", f.task.pipe.methods())
	}
}

// Damage already known is refused as unavailable through the composed selector,
// not reported as an unknown outcome of a selection that never started.
func TestTaskSelectorFollowupOverAKnownUnreadableJournalSelectsNothing(t *testing.T) {
	s, f, h, journal := taskSelectorCompleted(t, "")
	ctx := context.Background()
	journal.damaged = true
	before, routes := f.task.pipe.methods(), f.profile.retained().Routes
	next, err := s.ContinueCodex(ctx, *h, "create", f.input.ChatHandle)
	if next != nil {
		t.Fatal("address over an unreadable journal", next)
	}
	runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if len(taskSelectorTurns(t, s)) != 1 || f.profile.retained().Routes != routes || len(f.profile.ownedClients()) != 1 || !slices.Equal(before, f.task.pipe.methods()) {
		t.Fatal("refused follow-up registered or sent something", f.task.pipe.methods())
	}
}

// TaskSelector drives the composed selector with plain arguments, beside the
// surface it selects into.
type TaskSelector struct {
	surface  *TaskSurface
	selector *profile.Selector
}

func newTaskSelector(surface *TaskSurface) (*TaskSelector, error) {
	selector, err := container.NewTaskSelector(surface.Surface, surface.profile.TaskProfile)
	if err != nil {
		return nil, err
	}
	return &TaskSelector{surface: surface, selector: selector}, nil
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

func (s *TaskSelector) BeginCodex(ctx context.Context, source CodexTaskSource) (*wire.TaskHandle, error) {
	return taskSelectorHandle(s.selector.Begin(ctx, profile.BeginCommand{Selection: codexclient.ProfileSelection{Selection: source.Selection, Followup: source.Followup},
		Authority: source.Authority, Delivery: source.Delivery, ChatHandle: source.ChatHandle, Parent: task.Parent(source.Parent)}))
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
		Selected: snap, ReadCurrent: current.read, Verifier: f.task.pipe,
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
	if f.task.pipe.launches.Load() != 0 || f.task.store.snapshot != nil {
		t.Fatal("source selection caused an effect")
	}
	first := s.surface.handles[h.HandleId]
	created, err := first.Create(ctx, "create", TaskIngressCreateRequest{Message: "actual current authority"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	f.task.pipe.complete("turn-1")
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
	original := taskSelectorTurns(t, s)[h.HandleId].Turn.Authority.(*profile.Source)
	renewed := taskSelectorTurns(t, s)[next.HandleId].Turn.Authority.(*profile.Source)
	originalGrant, originalParent := original.Joined()
	renewedGrant, renewedParent := renewed.Joined()
	if original == renewed || originalGrant != renewedGrant || originalParent == renewedParent {
		t.Fatal("follow-up replaced grant authority or retained stale parent peer")
	}
	second := s.surface.handles[next.HandleId]
	continued, err := second.Continue(ctx, "follow", TaskIngressContinueRequest{DispatchID: "create", Message: "same coding thread"})
	if err != nil || continued.Receipt.State != controlct.Known || continued.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || continued.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(continued, err)
	}
	if f.task.pipe.launches.Load() != 1 || f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 2 {
		t.Fatal("provider lifetime replaced")
	}
	prior, err := second.Result(ctx, TaskIngressDispatchRequest{DispatchID: "create"})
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
			f.task.pipe.notifications = func(req taskIngressTestRPC) [][]byte {
				if req.Method == "model/list" && catalogues.Add(1) == 2 {
					if cut == "settings" {
						current.withdraw()
					} else if err := f.parent.Conversation.Cancel(ctx); err != nil {
						t.Error(err)
					}
					cutReached.Store(true)
				}
				return nil
			}
			out, err := s.surface.handles[h.HandleId].Create(ctx, "create", TaskIngressCreateRequest{Message: "must not send after withdrawal"})
			if !cutReached.Load() || (err == nil && out != nil && out.Receipt.State == controlct.Known) || f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 {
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
	if f.profile.retained().Tasks != 0 || len(taskSelectorTurns(t, s)) != 0 || f.task.pipe.launches.Load() != 0 || f.task.store.snapshot != nil {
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
	return taskSelectorHandle(s.selector.Current(ctx, profile.CurrentCommand{Authority: authority, Selection: selection,
		Delivery: input.Delivery, ChatHandle: input.ChatHandle, Parent: task.Parent(input.Parent)}))
}
