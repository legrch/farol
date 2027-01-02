package continuity

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

var (
	bg      = context.Background()
	binding = session.Binding{
		OwnerID:           "owner-1",
		TaskID:            "thread-1",
		HostThreadID:      "thread-1",
		SessionID:         "thread-1",
		ProviderProfileID: "profile-1",
		ModelID:           "chatgpt-web/model-1",
		Mode:              "model-1",
	}
	request = session.Request{
		OperationID:    "operation-1",
		Source:         session.RetainedAgent,
		SourceBoundary: "message-9",
	}
	command = compactCommand{
		Binding: binding,
		Request: request,
	}
	failed = errors.New("port failed")
)

func content() any {
	return session.Content{
		Goal:         "goal",
		NextSafeStep: "continue",
	}.Value()
}

func summarizer(engine, provider, boundary string) any {
	return codec.Object{
		{
			Name:  "providerOperationId",
			Value: "provider-1",
		}, {
			Name:  "sourceBoundary",
			Value: boundary,
		},
		{
			Name:  "sourceCursor",
			Value: "cursor-1",
		}, {
			Name:  "engine",
			Value: engine,
		}, {
			Name:  "provider",
			Value: provider,
		},
		{
			Name:  "observedModel",
			Value: nil,
		}, {
			Name:  "observedEffort",
			Value: nil,
		},
	}
}

func completed() session.SummaryReceipt {
	return session.SummaryReceipt{
		Outcome:             session.ReceiptCompleted,
		ProviderOperationID: "provider-1",
		SourceCursor:        "cursor-1",
		Content:             content(),
		Summarizer:          summarizer("current_chatgpt", "chatgpt-web", request.SourceBoundary),
	}
}

// launch is the continuity of one launch over doubles that keep nothing, where
// deps names none.
func launch(deps Deps) *Capability {
	if deps.Store == nil {
		deps.Store = newMemory()
	}
	if deps.Tasks == nil {
		deps.Tasks = stored{}
	}
	if deps.Traces == nil {
		deps.Traces = &traces{}
	}
	if deps.Fences == nil {
		deps.Fences = &fences{}
	}
	if deps.Records == nil {
		deps.Records = &records{}
	}
	deps.Clock, deps.IDs = &outside{}, &outside{}
	return New(deps)
}

func fenceOf(r *Capability) *session.Fence {
	fence, concluded := r.Concluded()
	if !concluded {
		return nil
	}
	return &fence
}

func TestALaunchWithoutAStoreRecoversAndConcludesNothing(t *testing.T) {
	var absent *Capability
	_, recovered := absent.Recover(context.Background(), capabilityport.RecoverContextParams{
		Tasks:  nil,
		Loaded: false,
	})
	removed := absent.Delete(context.Background(), "task")
	for _, err := range []error{recovered, removed} {
		if failure.Of(err) != failure.Unavailable {
			t.Fatal(err)
		}
	}
	if fenceOf(absent) != nil {
		t.Fatal("concluded")
	}
}

// The last record is what sends the next launch into the store, so none comes
// down before the missing ones were raised, or something else stands.
func TestNoFenceComesDownBeforeTheRecoveryConcluded(t *testing.T) {
	for name, c := range map[string]struct {
		run    bool
		none   bool
		tasks  stored
		fail   bool
		unheld bool
		follow bool
	}{
		"not run":                     {},
		"nothing stood":               {run: true, none: true, follow: true},
		"reconciled":                  {run: true, follow: true},
		"the store was not read":      {run: true, tasks: stored{tasksErr: failed}},
		"a task was not read":         {run: true, tasks: stored{tasks: []session.TaskBinding{{Key: "k"}}}},
		"held by the sentinel":        {run: true, fail: true, follow: true},
		"not even the sentinel holds": {run: true, fail: true, unheld: true},
	} {
		t.Run(name, func(t *testing.T) {
			records := &fences{
				standing: !c.none,
				fail:     c.fail,
				unheld:   c.unheld,
			}
			var r *Capability
			down := func() {
				r.lower(context.Background(), "operation")
				r.release(context.Background(), "task")
			}
			during, tasks := 0, c.tasks
			tasks.during = func() { down(); during = len(records.lowered) + len(records.released) }
			r = launch(Deps{
				Tasks:  tasks,
				Fences: records,
			})
			down()
			if len(records.lowered)+len(records.released) != 0 {
				t.Fatal("before it ran")
			}
			if c.run {
				if _, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
					Tasks:  nil,
					Loaded: false,
				}); err != nil {
					t.Fatal(err)
				}
			}
			down()
			if during != 0 || (len(records.lowered) == 1) != c.follow || (len(records.released) == 1) != c.follow {
				t.Fatal(during, records.lowered, records.released)
			}
		})
	}
}

// memory is a store in memory. fail names a call, and its ordinal, that fails.
type memory struct {
	mu          sync.Mutex
	sessions    map[session.Binding]session.Session
	checkpoints map[string]session.Envelope
	originals   map[string]session.Original
	admissions  map[string]session.Admission
	leased      map[string]bool
	fail        string
	calls       []string
	saved       []session.Phase
}

func newMemory() *memory {
	return &memory{
		sessions:    map[session.Binding]session.Session{},
		checkpoints: map[string]session.Envelope{},
		originals:   map[string]session.Original{},
		admissions:  map[string]session.Admission{},
		leased:      map[string]bool{},
	}
}

// enter records a call and says whether it is the one to fail.
func (m *memory) enter(call string) error {
	m.calls = append(m.calls, call)
	name, nth, _ := strings.Cut(m.fail, "#")
	if name != call {
		return nil
	}
	seen := 0
	for _, made := range m.calls {
		if made == call {
			seen++
		}
	}
	if want, _ := strconv.Atoi(nth); nth == "" || seen == want {
		return failed
	}
	return nil
}

func (m *memory) FindSession(_ context.Context, b session.Binding) (*session.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("load"); err != nil {
		return nil, err
	}
	for stored, s := range m.sessions {
		if stored.TaskID == b.TaskID {
			return &s, nil
		}
	}
	return nil, nil
}

func (m *memory) SaveSession(_ context.Context, p repoport.SaveSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("save"); err != nil {
		return err
	}
	if m.leased[p.Next.Binding().TaskID] && p.Grant == nil {
		return failed
	}
	m.sessions[p.Next.Binding()] = p.Next
	m.saved = append(m.saved, p.Next.Phase())
	return nil
}

func (m *memory) DeleteCheckpoint(_ context.Context, p repoport.DeleteCheckpointParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("deleteCheckpoint"); err != nil {
		return err
	}
	delete(m.checkpoints, p.Binding.TaskID+"/"+p.ID)
	return nil
}

func (m *memory) AdmitAttempt(_ context.Context, p session.Admission) (session.Admitted, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("admit"); err != nil {
		return session.Admitted{}, err
	}
	if m.leased[p.Binding.TaskID] {
		return session.Admitted{}, nil
	}
	asked := session.Admission{
		Binding:     p.Binding,
		SourceEpoch: p.SourceEpoch,
		Request:     p.Request,
	}
	for _, key := range []string{p.Binding.TaskID + "/" + strconv.FormatInt(p.SourceEpoch, 10), p.Binding.TaskID + "/" + p.Request.SourceBoundary} {
		if admitted, ok := m.admissions[key]; ok {
			if conflict := admitted.Conflict(asked); conflict != "" && !m.sessions[p.Binding].Abandoned(admitted) {
				return session.Admitted{Conflict: conflict}, nil
			}
		}
		m.admissions[key] = asked
	}
	m.leased[p.Binding.TaskID] = true
	return session.Admitted{
		Grant: &session.Grant{
			SessionKey: p.Binding.TaskID,
			Token:      "token",
		},
		Admission: asked,
	}, nil
}

func (m *memory) ReleaseGrant(_ context.Context, grant session.Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("release"); err != nil {
		return err
	}
	delete(m.leased, grant.SessionKey)
	return nil
}

func (m *memory) PutCheckpoint(_ context.Context, c session.Envelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("putCheckpoint"); err != nil {
		return err
	}
	if _, err := session.ValidateEnvelope(c.Value(), contentBytes); err != nil {
		return err
	}
	m.checkpoints[c.Binding.TaskID+"/"+c.CheckpointID] = c
	return nil
}

func (m *memory) FindOriginal(_ context.Context, p repoport.TraceParams) (*session.Original, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("source"); err != nil {
		return nil, err
	}
	o, ok := m.originals[p.Binding.TaskID+"/"+p.OperationID]
	if !(ok) {
		return nil, nil
	}
	return &o, nil
}

// outside names what a compaction stores; fail names a call that fails.
type outside struct {
	fail map[string]error
}

func (o *outside) Now() time.Time              { return time.UnixMilli(1000) }
func (o *outside) Checkpoint() (string, error) { return "checkpoint-1", o.fail["id"] }

// traces is what a summary turn recorded; fail names one call that fails.
type traces struct {
	attempts  map[string]session.Attempt
	summaries map[string]session.Summary
	fail      string
	// effects is each conclusion it was asked for.
	effects []string
}

func (t *traces) err(call string) error {
	if t.fail == call {
		return failed
	}
	return nil
}

func (t *traces) FindAttempt(_ context.Context, p repoport.TraceParams) (*session.Attempt, error) {
	a, ok := t.attempts[p.OperationID]
	if !(ok) {
		return nil, t.err("attempt")
	}
	return &a, t.err("attempt")
}

func (t *traces) DeleteAttempt(_ context.Context, p repoport.TraceParams) error {
	if err := t.err("deleteAttempt"); err != nil {
		return err
	}
	delete(t.attempts, p.OperationID)
	return nil
}

func (t *traces) FindSummary(_ context.Context, p repoport.TraceParams) (*session.Summary, error) {
	s, ok := t.summaries[p.OperationID]
	if !(ok) {
		return nil, t.err("summary")
	}
	return &s, t.err("summary")
}

func (t *traces) DeleteSummary(_ context.Context, p repoport.TraceParams) error {
	t.effects = append(t.effects, "conclude")
	if err := t.err("deleteSummary"); err != nil {
		return err
	}
	delete(t.summaries, p.OperationID)
	return nil
}

type stored struct {
	tasks       []session.TaskBinding
	attempts    []session.Attempt
	tasksErr    error
	attemptsErr error
	deleted     *[]string
	deleteErr   error
	sweepErr    error
	// removed is the binding of each deleted task; swept, bound and gone are
	// what each sweep was given and took; during runs inside one.
	removed *[]session.Binding
	swept   *[]session.Inventory
	bound   *[]session.Binding
	gone    *[]string
	during  func()
}

func (s stored) ListTasks(context.Context) ([]session.TaskBinding, error) { return s.tasks, s.tasksErr }

func (s stored) DeleteTask(_ context.Context, b session.Binding) error {
	if s.deleted != nil {
		*s.deleted = append(*s.deleted, b.TaskID)
	}
	if s.removed != nil {
		*s.removed = append(*s.removed, b)
	}
	return s.deleteErr
}

func (s stored) SweepTasks(_ context.Context, params repoport.SweepTasksParams) (session.Swept, error) {
	if s.during != nil {
		s.during()
	}
	if s.swept != nil {
		*s.swept = append(*s.swept, params.Live)
	}
	if s.bound != nil {
		*s.bound = append(*s.bound, params.BindingFor("task"))
	}
	if s.sweepErr != nil {
		return session.Swept{}, s.sweepErr
	}
	if !params.Live.Loaded {
		return session.Swept{}, nil
	}
	if s.gone != nil {
		*s.gone = append(*s.gone, params.BindingFor("gone").TaskID)
	}
	return session.Swept{Deleted: []string{params.BindingFor("gone").TaskID}}, nil
}

func (s stored) ListAttempts(context.Context, session.Binding) ([]session.Attempt, error) {
	return s.attempts, s.attemptsErr
}

type fences struct {
	reconciled [][]clientport.FencedSummary
	raised     []string
	lowered    []string
	released   []string
	fail       bool
	unheld     bool
	deaf       bool
	// standing and unlisted are what Standing answers; listed counts it.
	standing bool
	unlisted error
	listed   int
	// during runs while Standing lists.
	during func()
}

func (f *fences) Raise(_ context.Context, params clientport.RaiseParams) error {
	if f.unheld {
		return failed
	}
	f.raised = append(f.raised, params.OperationID)
	return nil
}

func (f *fences) Lower(_ context.Context, op string) error {
	f.lowered = append(f.lowered, op)
	return nil
}

func (f *fences) Release(_ context.Context, task string) error {
	if f.deaf {
		return failed
	}
	f.released = append(f.released, task)
	return nil
}

func (f *fences) Standing(context.Context) (bool, error) {
	f.listed++
	if f.during != nil {
		f.during()
	}
	return f.standing, f.unlisted
}

func (f *fences) Reconcile(_ context.Context, open []clientport.FencedSummary) error {
	if f.fail {
		return failed
	}
	f.reconciled = append(f.reconciled, open)
	return nil
}

type records struct {
	count int
}

func (r *records) PutRecovery(context.Context, repoport.Recovery) error {
	r.count++
	return nil
}

func ptr(value string) *string { return &value }
