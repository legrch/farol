package session

// The cases are those the TypeScript compaction use case was held to, under
// their names.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

var (
	bg      = context.Background()
	binding = session.Binding{
		OwnerID: "owner-1", TaskID: "thread-1", HostThreadID: "thread-1", SessionID: "thread-1",
		ProviderProfileID: "profile-1", ModelID: "chatgpt-web/model-1", Mode: "model-1",
	}
	request = session.Request{OperationID: "operation-1", Source: session.RetainedAgent, SourceBoundary: "message-9"}
	command = CompactCommand{Binding: binding, Request: request}
	failed  = errors.New("port failed")
)

func content() any {
	return session.Content{Goal: "goal", NextSafeStep: "continue"}.Value()
}

func completed() session.SummaryReceipt {
	return session.SummaryReceipt{
		Outcome: session.ReceiptCompleted, ProviderOperationID: "provider-1", SourceCursor: "cursor-1", Content: content(),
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
		sessions: map[session.Binding]session.Session{}, checkpoints: map[string]session.Envelope{},
		originals: map[string]session.Original{}, admissions: map[string]session.Admission{}, leased: map[string]bool{},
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

func (m *memory) Load(_ context.Context, b session.Binding) (session.Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("load"); err != nil {
		return session.Session{}, false, err
	}
	for stored, s := range m.sessions {
		if stored.TaskID == b.TaskID {
			return s, true, nil
		}
	}
	return session.Session{}, false, nil
}

func (m *memory) Save(_ context.Context, next session.Session, grant *session.Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("save"); err != nil {
		return err
	}
	if m.leased[next.Binding.TaskID] && grant == nil {
		return failed
	}
	m.sessions[next.Binding] = next
	m.saved = append(m.saved, next.Phase)
	return nil
}

func (m *memory) DeleteCheckpoint(_ context.Context, b session.Binding, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("deleteCheckpoint"); err != nil {
		return err
	}
	delete(m.checkpoints, b.TaskID+"/"+id)
	return nil
}

func (m *memory) Admit(_ context.Context, b session.Binding, epoch int64, r session.Request) (session.Admitted, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("admit"); err != nil {
		return session.Admitted{}, err
	}
	if m.leased[b.TaskID] {
		return session.Admitted{}, nil
	}
	asked := session.Admission{Binding: b, SourceEpoch: epoch, Request: r}
	for _, key := range []string{b.TaskID + "/" + strconv.FormatInt(epoch, 10), b.TaskID + "/" + r.SourceBoundary} {
		if admitted, ok := m.admissions[key]; ok {
			if conflict := admitted.Conflict(asked); conflict != "" && !m.sessions[b].Abandoned(admitted) {
				return session.Admitted{Conflict: conflict}, nil
			}
		}
		m.admissions[key] = asked
	}
	m.leased[b.TaskID] = true
	return session.Admitted{Grant: &session.Grant{SessionKey: b.TaskID, Token: "token"}, Admission: asked}, nil
}

func (m *memory) Release(_ context.Context, grant session.Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("release"); err != nil {
		return err
	}
	delete(m.leased, grant.SessionKey)
	return nil
}

func (m *memory) Checkpoint(_ context.Context, b session.Binding, id string) (session.Envelope, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("checkpoint"); err != nil {
		return session.Envelope{}, false, err
	}
	c, ok := m.checkpoints[b.TaskID+"/"+id]
	return c, ok, nil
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

func (m *memory) Source(_ context.Context, b session.Binding, operation string) (session.Original, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("source"); err != nil {
		return session.Original{}, false, err
	}
	o, ok := m.originals[b.TaskID+"/"+operation]
	return o, ok, nil
}

func (m *memory) PutSource(_ context.Context, o session.Original) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("putSource"); err != nil {
		return err
	}
	m.originals[o.Binding.TaskID+"/"+o.OperationID] = o
	return nil
}

func (m *memory) DeleteSource(_ context.Context, b session.Binding, operation string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.enter("deleteSource"); err != nil {
		return err
	}
	delete(m.originals, b.TaskID+"/"+operation)
	return nil
}

// outside is every effect of a compaction.
type outside struct {
	mu      sync.Mutex
	effects []string
	summary session.SummaryReceipt
	seen    *session.SummaryReceipt
	ready   session.Receipt
	offer   session.Receipt
	found   session.Receipt
	retired session.Receipt
	fail    map[string]error
	before  map[string]func()
}

func newOutside() *outside {
	return &outside{
		summary: completed(), ready: session.Receipt{Outcome: session.ReceiptReady},
		offer:   session.Receipt{Outcome: session.ReceiptConfirmed, HostContextRef: "host-1"},
		found:   session.Receipt{Outcome: session.ReceiptConfirmed, HostContextRef: "host-1"},
		retired: session.Receipt{Outcome: session.ReceiptRetired},
		fail:    map[string]error{}, before: map[string]func(){},
	}
}

func (o *outside) effect(name string) error {
	o.mu.Lock()
	o.effects = append(o.effects, name)
	before := o.before[name]
	o.mu.Unlock()
	if before != nil {
		before()
	}
	return o.fail[name]
}

func (o *outside) Request(context.Context, session.SummaryAsk) (session.SummaryReceipt, error) {
	return o.summary, o.effect("request")
}

func (o *outside) Observe(context.Context, session.SummaryAsk) (session.SummaryReceipt, error) {
	err := o.effect("observe")
	if o.seen != nil {
		return *o.seen, err
	}
	return o.summary, err
}

func (o *outside) Known(context.Context, session.SummaryAsk) (session.SummaryReceipt, bool, error) {
	return session.SummaryReceipt{}, false, o.effect("known")
}

func (o *outside) Conclude(context.Context, session.SummaryAsk) error {
	return o.effect("conclude")
}

func (o *outside) Preflight(context.Context, session.Envelope) (session.Receipt, error) {
	return o.ready, o.effect("preflight")
}

func (o *outside) Offer(context.Context, session.Envelope) (session.Receipt, error) {
	return o.offer, o.effect("offer")
}

func (o *outside) Reconcile(context.Context, session.Envelope) (session.Receipt, error) {
	return o.found, o.effect("reconcile")
}

func (o *outside) Retire(context.Context, session.RetirementAsk) (session.Receipt, error) {
	return o.retired, o.effect("retire")
}

func (o *outside) Now() time.Time              { return time.UnixMilli(1000) }
func (o *outside) Checkpoint() (string, error) { return "checkpoint-1", nil }

func (o *outside) did(names ...string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Equal(o.effects, names)
}

type harness struct {
	t       *testing.T
	store   *memory
	out     *outside
	service *Compaction
	states  []session.Phase
}

func arrange(t *testing.T) *harness {
	h := &harness{t: t, store: newMemory(), out: newOutside()}
	h.service = NewCompaction(CompactionDependencies{
		Store: h.store, Summarizer: h.out, Host: h.out, Retirement: h.out, Clock: h.out, IDs: h.out, Gate: &sync.Mutex{},
		MaximumContent: contentBytes, Persisted: func(s session.Session) { h.states = append(h.states, s.Phase) },
	})
	return h
}

func (h *harness) compact() (*CompactResult, error) { return h.service.Compact(bg, command) }

// answers requires a session left in a phase, with a blocked code when named.
func (h *harness) answers(phase session.Phase, code string) *CompactResult {
	h.t.Helper()
	result, err := h.compact()
	if err != nil {
		h.t.Fatalf("%v", err)
	}
	got := ""
	if result.Session.BlockedCode != nil {
		got = *result.Session.BlockedCode
	}
	if result.Session.Phase != phase || got != code {
		h.t.Errorf("%s %q want %s %q", result.Session.Phase, got, phase, code)
	}
	return result
}

func (h *harness) refuses(want Code) {
	h.t.Helper()
	if _, err := h.compact(); !errors.Is(err, want) {
		h.t.Errorf("%v want %s", err, want)
	}
}

func step(t *testing.T) func(session.Session, error) session.Session {
	return func(s session.Session, err error) session.Session {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

// stored is the session and the checkpoint of a compaction stopped at a phase.
func (h *harness) at(phase session.Phase) session.Session {
	h.t.Helper()
	must := step(h.t)
	s := must(session.New(binding).BeginCompaction(request))
	for s.Phase != phase {
		switch s.Phase {
		case session.Quiescing:
			s = must(s.RequestCheckpoint())
		case session.CheckpointRequested:
			c := h.envelope(must(s.MarkSummaryDispatchObserved()))
			s = must(s.RecordValidatedCheckpoint(c.Identity()))
		case session.Validated:
			s = must(s.MarkCheckpointStored())
		case session.DurablyStored:
			s = must(s.OfferCheckpointHandoff())
		case session.HandoffOffered:
			s = must(s.ConfirmHostContext("host-1"))
		case session.HostContextConfirmed:
			s = must(s.MarkOldEpochRetired())
		default:
			h.t.Fatal("no way from " + s.Phase)
		}
	}
	h.store.sessions[binding] = s
	return s
}

func (h *harness) envelope(s session.Session) session.Envelope {
	h.t.Helper()
	valid, err := session.ValidateContent(content(), contentBytes)
	if err != nil {
		h.t.Fatal(err)
	}
	c, err := session.NewEnvelope(s, valid, session.Metadata{
		CheckpointID: "checkpoint-1", ProviderOperationID: "provider-1", SourceCursor: "cursor-1", CreatedAt: 1000,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) seed() {
	h.t.Helper()
	s := step(h.t)(session.New(binding).BeginCompaction(request))
	s = step(h.t)(s.RequestCheckpoint())
	h.store.checkpoints[binding.TaskID+"/checkpoint-1"] = h.envelope(s)
}

// done is a session whose compaction completed.
func (h *harness) done() session.Session {
	h.t.Helper()
	s := step(h.t)(h.at(session.OldEpochRetired).ActivateNextEpoch())
	h.store.sessions[binding] = s
	return s
}

func TestCompactContext(t *testing.T) {
	cases := map[string]func(*testing.T, *harness){
		"persists, hands off, retires and begins one epoch": func(t *testing.T, h *harness) {
			result := h.answers(session.Active, "")
			if result.Session.Epoch != 2 || result.Checkpoint == nil || !h.out.did("request", "preflight", "offer", "retire") {
				t.Errorf("%+v %v", result.Session, h.out.effects)
			}
			want := []session.Phase{session.Quiescing, session.CheckpointRequested, session.CheckpointRequested,
				session.Validated, session.DurablyStored, session.HandoffOffered, session.HostContextConfirmed,
				session.OldEpochRetired, session.Active}
			if !slices.Equal(h.store.saved, want) || !slices.Equal(h.states, want) || len(h.store.leased) != 0 {
				t.Errorf("%v %v", h.store.saved, h.states)
			}
		},
		"every intent is durable before its effect": func(t *testing.T, h *harness) {
			phase := func(want session.Phase) func() {
				return func() {
					if got := h.store.sessions[binding].Phase; got != want {
						t.Errorf("effect in %s want %s", got, want)
					}
				}
			}
			h.out.before["request"] = phase(session.CheckpointRequested)
			h.out.before["offer"] = phase(session.HandoffOffered)
			h.out.before["retire"] = phase(session.HostContextConfirmed)
			h.answers(session.Active, "")
		},
		"coalesces concurrent triggers into one summary and one epoch change": func(t *testing.T, h *harness) {
			entered, finish := make(chan struct{}), make(chan struct{})
			h.out.before["request"] = func() { close(entered); <-finish }
			answers := make(chan *CompactResult, 2)
			go func() { result, _ := h.compact(); answers <- result }()
			<-entered
			joined := &watched{Context: bg, asked: make(chan struct{})}
			go func() { result, _ := h.service.Compact(joined, command); answers <- result }()
			<-joined.asked
			canceled, cancel := context.WithCancel(bg)
			cancel()
			if _, err := h.service.Compact(canceled, command); !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
			close(finish)
			first, second := <-answers, <-answers
			if first == nil || first != second || !h.out.did("request", "preflight", "offer", "retire") {
				t.Errorf("%v %v %v", first, second, h.out.effects)
			}
		},
		"serializes distinct triggers for the same source boundary": func(t *testing.T, h *harness) {
			entered, finish := make(chan struct{}), make(chan struct{})
			h.out.before["request"] = func() { close(entered); <-finish }
			done := make(chan struct{})
			go func() { h.compact(); close(done) }()
			<-entered
			other := command
			other.Request.OperationID = "operation-2"
			if _, err := h.service.Compact(bg, other); !errors.Is(err, AdmissionConflict) {
				t.Error(err)
			}
			close(finish)
			<-done
			if _, err := h.service.Compact(bg, other); !errors.Is(err, AdmissionConflict) {
				t.Error(err)
			}
		},
		"rejects an in-flight trigger with a foreign immutable binding": func(t *testing.T, h *harness) {
			entered, finish := make(chan struct{}), make(chan struct{})
			h.out.before["request"] = func() { close(entered); <-finish }
			done := make(chan struct{})
			go func() { h.compact(); close(done) }()
			<-entered
			other := command
			other.Binding.ModelID = "model-2"
			if _, err := h.service.Compact(bg, other); !errors.Is(err, BindingConflict) {
				t.Error(err)
			}
			close(finish)
			<-done
		},
		"fences two coordinators sharing one durable session": func(t *testing.T, h *harness) {
			h.store.leased[binding.TaskID] = true
			h.refuses(InProgress)
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"reloads the durable session after a delayed admission and reuses the completed result": func(t *testing.T, h *harness) {
			h.seed()
			late := &delayed{memory: h.store, after: func() { h.done() }}
			h.service.deps.Store = late
			result := h.answers(session.Active, "")
			if result.Session.Epoch != 2 || result.Checkpoint == nil || !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"refuses a session that moved to another epoch before the lease": func(t *testing.T, h *harness) {
			h.service.deps.Store = &delayed{memory: h.store, after: func() {
				s := h.at(session.CheckpointRequested)
				s.Operation.SourceEpoch = 2
				h.store.sessions[binding] = s
			}}
			h.refuses(AdmissionConflict)
		},
		"fails closed when the durable admission lease cannot be released": func(t *testing.T, h *harness) {
			h.store.fail = "release"
			h.refuses(RepositoryFailed)
		},
		"fails closed when durable admission cannot be read": func(t *testing.T, h *harness) {
			h.store.fail = "admit"
			h.refuses(RepositoryFailed)
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"maps durable admission binding conflicts without starting work": func(t *testing.T, h *harness) {
			other := binding
			other.ModelID = "model-2"
			h.store.admissions[binding.TaskID+"/1"] = session.Admission{Binding: other, SourceEpoch: 1, Request: request}
			h.refuses(BindingConflict)
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"releases the admission while preserving an unexpected execution error": func(t *testing.T, h *harness) {
			h.out.before["request"] = func() { panic("adapter broke") }
			func() {
				defer func() {
					if recover() == nil {
						t.Error("swallowed")
					}
				}()
				h.compact()
			}()
			if len(h.store.leased) != 0 || len(h.service.running) != 0 {
				t.Error("held")
			}
		},
		"keeps unrelated sessions independent while each is admitted once": func(t *testing.T, h *harness) {
			entered, finish := make(chan struct{}), make(chan struct{})
			var once sync.Once
			h.out.before["request"] = func() {
				first := false
				once.Do(func() { first = true })
				if first {
					close(entered)
					<-finish
				}
			}
			done := make(chan struct{})
			go func() { h.compact(); close(done) }()
			<-entered
			other := command
			other.Binding.TaskID, other.Binding.SessionID = "thread-2", "thread-2"
			if _, err := h.service.Compact(bg, other); err != nil {
				t.Error(err)
			}
			close(finish)
			<-done
		},
		"fails closed when context state cannot be loaded or persisted": func(t *testing.T, h *harness) {
			for _, call := range []string{"load", "load#2", "save#1", "save#2"} {
				h := arrange(t)
				h.store.fail = call
				h.refuses(RepositoryFailed)
				if !h.out.did() || len(h.store.leased) != 0 {
					t.Error(call, h.out.effects)
				}
			}
		},
		"rejects foreign repository state and malformed persisted stages": func(t *testing.T, h *harness) {
			foreign := binding
			foreign.ModelID = "model-2"
			h.store.sessions[foreign] = session.New(foreign)
			h.refuses(BindingConflict)
			for _, phase := range []session.Phase{session.CheckpointRequested, session.Validated} {
				h := arrange(t)
				h.store.sessions[binding] = session.Session{Binding: binding, Epoch: 1, Phase: phase}
				h.refuses(TransitionFailed)
			}
		},
		"returns the same completed checkpoint without any repeated side effect": func(t *testing.T, h *harness) {
			h.seed()
			h.done()
			result := h.answers(session.Active, "")
			if result.Session.Epoch != 2 || result.Checkpoint.CheckpointID != "checkpoint-1" || !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"rejects completed-operation replay with a changed payload": func(t *testing.T, h *harness) {
			h.seed()
			h.done()
			for _, change := range []func(*session.Request){
				func(r *session.Request) { r.SourceBoundary = "message-forged" },
				func(r *session.Request) { r.OperationID = "operation-2" },
			} {
				other := command
				change(&other.Request)
				if _, err := h.service.Compact(bg, other); !errors.Is(err, AdmissionConflict) {
					t.Error(err)
				}
			}
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"does not replay a legacy completed id without its full payload": func(t *testing.T, h *harness) {
			h.seed()
			s := h.done()
			s.LastCompletedRequest = nil
			h.store.sessions[binding] = s
			h.refuses(AdmissionConflict)
		},
		"rejects a repeated completed operation with no checkpoint reference": func(t *testing.T, h *harness) {
			s := h.done()
			s.LastCheckpointID = nil
			h.store.sessions[binding] = s
			h.refuses(CheckpointMissing)
		},
		"rejects an invalid new operation and malformed quiescing state": func(t *testing.T, h *harness) {
			for _, change := range []func(*CompactCommand){
				func(c *CompactCommand) { c.Request.OperationID = "" },
				func(c *CompactCommand) { c.Binding.OwnerID = "" },
			} {
				other := command
				change(&other)
				if _, err := h.service.Compact(bg, other); !errors.Is(err, TransitionFailed) {
					t.Error(err)
				}
			}
			h.store.sessions[binding] = session.Session{Binding: binding, Epoch: 1, Phase: session.Quiescing}
			h.refuses(TransitionFailed)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, arrange(t)) })
	}
}

// delayed lets the session move between the first read and the lease.
type delayed struct {
	*memory
	after func()
}

func (d *delayed) Admit(ctx context.Context, b session.Binding, epoch int64, r session.Request) (session.Admitted, error) {
	d.after()
	return d.memory.Admit(ctx, b, epoch, r)
}

// watched says when a call starts to wait for its end.
type watched struct {
	context.Context
	once  sync.Once
	asked chan struct{}
}

func (w *watched) Done() <-chan struct{} {
	w.once.Do(func() { close(w.asked) })
	return w.Context.Done()
}
