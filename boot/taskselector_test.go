package boot

// The selector uses real Root/Chat/Task owners with existing memory journal and
// net.Pipe Codex doubles. This does not qualify saved settings or native startup.
import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
)

func taskSelectorSetup(t *testing.T, drop bool) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle, *TaskIngress) {
	t.Helper()
	f := taskProfileTestSetup(t, drop)
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	selector, err := NewTaskSelector(surface)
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
	port.AdmissionJournal
	mode  string
	armed bool
	reads int
}

func (j *taskSelectorShiftJournal) Read(ctx context.Context, id string) (*port.Snapshot, error) {
	out, err := j.AdmissionJournal.Read(ctx, id)
	if !j.armed || out == nil {
		return out, err
	}
	if j.reads++; j.reads == 2 {
		if j.mode == "unreadable" {
			return nil, task.ErrUnavailable
		}
		changed := *out
		changed.Revision++
		return &changed, nil
	}
	return out, err
}

// taskSelectorShifted completes one task and fails its follow-up on the second
// completed read, the one taken after parent selection.
func taskSelectorShifted(t *testing.T, mode string) (*TaskSelector, *taskProfileTestFixture, *wire.TaskHandle) {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	journal := &taskSelectorShiftJournal{AdmissionJournal: f.task.store, mode: mode}
	f.profile.journal.Journal = journal
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewTaskSelector(surface)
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

// Pinned as it is: the failed journal read fenced the Task's owner, so the
// original address can be selected again but its follow-up address is refused.
func TestTaskSelectorFollowupOverAnUnreadableJournalSelectsAnUnusableAddress(t *testing.T) {
	s, f, h := taskSelectorShifted(t, "unreadable")
	g := taskSelectorReselect(t, s, f, h)
	before := f.task.pipe.methods()
	followed, err := g.Continue(context.Background(), "follow", TaskIngressContinueRequest{DispatchID: "create", Message: "refused follow-up"})
	var failure *TaskRuntimeFailure
	if followed != nil || !errors.As(err, &failure) || failure.Code != "TASK_UNAVAILABLE" {
		t.Fatal("fenced owner accepted a follow-up", followed, err)
	}
	if !slices.Equal(before, f.task.pipe.methods()) || f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 {
		t.Fatal("refused follow-up reached the provider", f.task.pipe.methods())
	}
	if _, admitted := f.task.store.ops["follow"]; admitted {
		t.Fatal("refused follow-up reached the journal")
	}
}
