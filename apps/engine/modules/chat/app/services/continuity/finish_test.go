package continuity

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

var (
	bg      = context.Background()
	binding = session.Binding{
		OwnerID: "owner-1", TaskID: "thread-1", HostThreadID: "thread-1", SessionID: "thread-1",
		ProviderProfileID: "profile-1", ModelID: "chatgpt-web/model-1", Mode: "model-1",
	}
	request = session.Request{OperationID: "operation-1", Source: session.RetainedAgent, SourceBoundary: "message-9"}
	command = compactCommand{Binding: binding, Request: request}
	failed  = errors.New("port failed")
)

func content() any {
	return session.Content{Goal: "goal", NextSafeStep: "continue"}.Value()
}

func summarizer(engine, provider, boundary string) any {
	return codec.Object{
		{Name: "providerOperationId", Value: "provider-1"}, {Name: "sourceBoundary", Value: boundary},
		{Name: "sourceCursor", Value: "cursor-1"}, {Name: "engine", Value: engine}, {Name: "provider", Value: provider},
		{Name: "observedModel", Value: nil}, {Name: "observedEffort", Value: nil},
	}
}

func completed() session.SummaryReceipt {
	return session.SummaryReceipt{
		Outcome: session.ReceiptCompleted, ProviderOperationID: "provider-1", SourceCursor: "cursor-1", Content: content(),
		Summarizer: summarizer("current_chatgpt", "chatgpt-web", request.SourceBoundary),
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

// outside is what a compaction asks of the outside.
type outside struct {
	effects []string
	receipt session.SummaryReceipt
	unknown bool
	fail    map[string]error
}

func newOutside() *outside { return &outside{receipt: completed(), fail: map[string]error{}} }

func (o *outside) Known(context.Context, session.SummaryAsk) (session.SummaryReceipt, bool, error) {
	o.effects = append(o.effects, "known")
	return o.receipt, !o.unknown, o.fail["known"]
}

func (o *outside) Conclude(context.Context, session.SummaryAsk) error {
	o.effects = append(o.effects, "conclude")
	return o.fail["conclude"]
}

func (o *outside) Now() time.Time              { return time.UnixMilli(1000) }
func (o *outside) Checkpoint() (string, error) { return "checkpoint-1", o.fail["id"] }

type harness struct {
	t       *testing.T
	store   *memory
	out     *outside
	service *compaction
	states  []session.Phase
}

func arrange(t *testing.T) *harness {
	h := &harness{t: t, store: newMemory(), out: newOutside()}
	h.service = newCompaction(compactionDependencies{
		Store: h.store, Summarizer: h.out, Clock: h.out, IDs: h.out,
		MaximumContent: contentBytes, Persisted: func(s session.Session) { h.states = append(h.states, s.Phase) },
	})
	return h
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

// at stores the session of a compaction stopped at a phase.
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

// stands requires the stored session at a phase, with a code when named, and no
// lease left behind.
func (h *harness) stands(phase session.Phase, code string) {
	h.t.Helper()
	s, got := h.store.sessions[binding], ""
	if s.BlockedCode != nil {
		got = *s.BlockedCode
	}
	if s.Phase != phase || got != code || len(h.store.leased) != 0 {
		h.t.Errorf("%s %q %v want %s %q", s.Phase, got, h.store.leased, phase, code)
	}
}

func TestSettle(t *testing.T) {
	for name, c := range map[string]struct {
		at      session.Phase
		arrange func(*harness)
		want    session.Phase
		code    string
		effects []string
	}{
		"nothing was asked yet": {session.Quiescing, nil, session.Active, "", nil},
		"a summary that never left is taken back": {session.CheckpointRequested, func(h *harness) {
			h.out.receipt = session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}
		}, session.Active, "", []string{"known"}},
		"a kept summary becomes the checkpoint": {session.CheckpointRequested, nil, session.DurablyStored, "", []string{"known"}},
		"what the records cannot say stays": {session.CheckpointRequested, func(h *harness) { h.out.unknown = true },
			session.CheckpointRequested, "", []string{"known"}},
		"a record that cannot be read concludes nothing": {session.CheckpointRequested, func(h *harness) { h.out.fail["known"] = failed },
			session.CheckpointRequested, "", []string{"known"}},
		"content that is no checkpoint blocks": {session.CheckpointRequested, func(h *harness) { h.out.receipt.Content = "text" },
			session.Blocked, session.ContentInvalid.Error(), []string{"known"}},
		"content over its bound blocks": {session.CheckpointRequested, func(h *harness) {
			h.out.receipt.Content = session.Content{Goal: strings.Repeat("g", contentBytes), NextSafeStep: "continue"}.Value()
		}, session.Blocked, session.ContentOversized.Error(), []string{"known"}},
		"a summarizer that is not the one of the source blocks": {session.CheckpointRequested, func(h *harness) {
			h.out.receipt.Summarizer = summarizer("current_chatgpt", "chatgpt-web", "message-other")
		}, session.Blocked, session.SummarizerMismatch.Error(), []string{"known"}},
		"a summarizer that does not read blocks": {session.CheckpointRequested, func(h *harness) {
			h.out.receipt.Summarizer = summarizer("codex_luna", "codex", request.SourceBoundary)
		}, session.Blocked, session.EnvelopeInvalid.Error(), []string{"known"}},
		"no name for the checkpoint": {session.CheckpointRequested, func(h *harness) { h.out.fail["id"] = failed },
			session.CheckpointRequested, "", []string{"known"}},
		"a checkpoint that cannot be written stays validated": {session.CheckpointRequested, func(h *harness) { h.store.fail = "putCheckpoint" },
			session.Validated, "", []string{"known"}},
		"a session that cannot be saved stays": {session.CheckpointRequested, func(h *harness) { h.store.fail = "save" },
			session.CheckpointRequested, "", []string{"known"}},
		"an admission that cannot be read changes nothing": {session.Quiescing, func(h *harness) { h.store.fail = "admit" },
			session.Quiescing, "", nil},
		"another phase is not settled": {session.HandoffOffered, nil, session.HandoffOffered, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(c.at)
			if c.arrange != nil {
				c.arrange(h)
			}
			h.service.settle(bg, command)
			h.stands(c.want, c.code)
			if !slices.Equal(h.out.effects, c.effects) {
				t.Error(h.out.effects)
			}
		})
	}
}

// Every step of a kept summary is durable, and told, before the next.
func TestASettledSummaryIsStoredStepByStep(t *testing.T) {
	h := arrange(t)
	h.at(session.CheckpointRequested)
	h.service.settle(bg, command)
	want := []session.Phase{session.CheckpointRequested, session.Validated, session.DurablyStored}
	kept, found := h.store.checkpoints[binding.TaskID+"/checkpoint-1"]
	if !slices.Equal(h.states, want) || !slices.Equal(h.store.saved, want) || !found || kept.SchemaVersion != 2 ||
		kept.OperationID != request.OperationID || kept.CreatedAt != 1000 {
		t.Fatal(h.states, h.store.saved, kept)
	}
	if o := h.store.sessions[binding].Operation; o.SummaryDispatch != session.ResultReceived || *o.CheckpointID != "checkpoint-1" {
		t.Fatalf("%+v", o)
	}
}

func TestGiveUp(t *testing.T) {
	for _, phase := range []session.Phase{session.Validated, session.DurablyStored, session.HandoffOffered} {
		t.Run(string(phase), func(t *testing.T) {
			h := arrange(t)
			h.store.checkpoints[binding.TaskID+"/checkpoint-1"] = session.Envelope{}
			h.at(phase)
			if err := h.service.giveUp(bg, command); err != nil {
				t.Fatal(err)
			}
			h.stands(session.Active, "")
			if len(h.store.checkpoints) != 0 || !slices.Equal(h.out.effects, []string{"conclude"}) {
				t.Error(h.store.checkpoints, h.out.effects)
			}
		})
	}
	// What cannot be ended now is ended by a later close.
	for name, c := range map[string]struct {
		at    session.Phase
		store string
		out   string
		want  failureCode
	}{
		"a compaction the host confirmed":   {at: session.HostContextConfirmed, want: transitionFailed},
		"what the summary left":             {at: session.HandoffOffered, out: "conclude", want: repositoryFailed},
		"the checkpoint":                    {at: session.HandoffOffered, store: "deleteCheckpoint", want: storeFailed},
		"the session":                       {at: session.HandoffOffered, store: "save", want: repositoryFailed},
		"the lease that is not given":       {at: session.HandoffOffered, store: "admit", want: repositoryFailed},
		"the session that cannot be loaded": {at: session.HandoffOffered, store: "load", want: repositoryFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(c.at)
			h.store.fail, h.out.fail[c.out] = c.store, failed
			if err := h.service.giveUp(bg, command); !errors.Is(err, c.want) {
				t.Error(err)
			}
			h.stands(c.at, "")
		})
	}
}

func TestRetired(t *testing.T) {
	stopped := func(h *harness, code string) {
		s := h.at(session.HostContextConfirmed)
		h.store.sessions[binding] = step(h.t)(s.MarkOutcomeUnknown(code))
	}
	for name, arranged := range map[string]func(*harness){
		"confirmed":              func(h *harness) { h.at(session.HostContextConfirmed) },
		"retired":                func(h *harness) { h.at(session.OldEpochRetired) },
		"stopped as it retired":  func(h *harness) { stopped(h, "SOURCE_RETIREMENT_UNKNOWN") },
		"stopped as it cleaned":  func(h *harness) { stopped(h, "CONTEXT_SUMMARY_CLEANUP_FAILED") },
		"stopped by a newer one": func(h *harness) { stopped(h, "SOURCE_RETIREMENT_SUPERSEDED") },
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			arranged(h)
			if err := h.service.retired(bg, command); err != nil {
				t.Fatal(err)
			}
			h.stands(session.Active, "")
			if s := h.store.sessions[binding]; s.Epoch != 2 || *s.LastCheckpointID != "checkpoint-1" ||
				!slices.Equal(h.out.effects, []string{"conclude"}) {
				t.Errorf("%+v %v", s, h.out.effects)
			}
		})
	}
	// Nothing is let go before what its summary left is concluded.
	h := arrange(t)
	h.at(session.HostContextConfirmed)
	h.out.fail["conclude"] = failed
	if err := h.service.retired(bg, command); !errors.Is(err, repositoryFailed) {
		t.Error(err)
	}
	h.stands(session.HostContextConfirmed, "")
	// An offer is no confirmation.
	h = arrange(t)
	h.at(session.HandoffOffered)
	if err := h.service.retired(bg, command); err != nil || len(h.out.effects) != 0 {
		t.Error(err, h.out.effects)
	}
	h.stands(session.HandoffOffered, "")
}

// One request alone holds the lease of a session, and a request that is not the
// stored one ends nothing.
func TestACompactionEndsOnlyUnderItsOwnLease(t *testing.T) {
	other := command
	other.Request.OperationID, other.Request.SourceBoundary = "operation-2", "message-10"
	foreign := command
	foreign.Binding.OwnerID = "owner-2"
	for name, c := range map[string]struct {
		cmd     compactCommand
		arrange func(*harness)
		want    failureCode
	}{
		"another holds it": {command, func(h *harness) { h.store.leased[binding.TaskID] = true }, inProgress},
		"another request":  {other, func(*harness) {}, transitionFailed},
		"another request that was admitted": {other, func(h *harness) {
			h.store.admissions[binding.TaskID+"/1"] = session.Admission{Binding: binding, SourceEpoch: 1, Request: request}
		}, admissionConflict},
		"another owner": {foreign, func(h *harness) {
			h.store.admissions[binding.TaskID+"/1"] = session.Admission{Binding: binding, SourceEpoch: 1, Request: request}
		}, bindingConflict},
		"a lease that is not given back": {command, func(h *harness) { h.store.fail = "release" }, repositoryFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(session.HandoffOffered)
			c.arrange(h)
			if err := h.service.giveUp(bg, c.cmd); !errors.Is(err, c.want) {
				t.Error(err)
			}
		})
	}
}
