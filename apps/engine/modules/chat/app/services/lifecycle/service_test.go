package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissioncontract "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
)

// These are injected port fixtures around the REAL owner and Mutex gate. They
// prove source sequencing/races, not disk durability, DOM or native Computer IO.
type journalFixture struct {
	mu        sync.Mutex
	opened    bool
	scope     journal.Scope
	writes    []repo.JournalWrite
	undone    int
	hook      func(repo.JournalWrite)
	fault     string
	openFault string
}

func (j *journalFixture) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.opened {
		return nil, errors.New("fixture already owned")
	}
	j.opened, j.scope = true, s
	head := &repo.JournalHead{Scope: s, Root: journal.Root{Device: 11, Inode: 23, OwnerUID: 501}}
	switch j.openFault {
	case "error":
		return nil, errors.New("private fresh journal failure")
	case "nil":
		return nil, nil
	case "scope":
		head.Scope.ProfileID = "other"
	case "revision":
		head.Revision = 1
	}
	return head, nil
}
func (j *journalFixture) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if j.hook != nil {
		j.hook(w)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	// The cancel of a preparation that was not handed out takes its place; both are
	// kept here, so that a case sees each.
	if n := len(j.writes); n > 0 && w.Entry.Kind == "cancel" && w.Revision == j.writes[n-1].Revision && j.writes[n-1].Entry.Effect == "prepare" {
		j.undone++
	}
	if w.Scope != j.scope || w.PreviousRevision != uint64(len(j.writes)-j.undone) || w.Revision != w.PreviousRevision+1 {
		return nil, errors.New("fixture CAS failed")
	}
	j.writes = append(j.writes, w) // publication-before-reply-loss window
	if j.fault == "error" {
		return nil, errors.New("private raw journal path")
	}
	if j.fault == "nil" {
		return nil, nil
	}
	reply := &repo.JournalReceipt{Write: w}
	switch j.fault {
	case "revision":
		reply.Write.Revision++
	case "scope":
		reply.Write.Scope.BackendGeneration = "other"
	case "entry":
		reply.Write.Entry.After.Identity.TaskID = "other"
	}
	return reply, nil
}
func (j *journalFixture) count() int { j.mu.Lock(); defer j.mu.Unlock(); return len(j.writes) }

// Retire is unreached here: retirementJournal scripts it.
func (*journalFixture) Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	panic("unused fixture capability")
}

type browserFixture struct {
	mu                      sync.Mutex
	prepares, sends         int
	prepareHook             func(client.PrepareRequest)
	sendHook                func(client.SendRequest)
	prepareFault, sendFault string
}

func (b *browserFixture) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	b.mu.Lock()
	b.prepares++
	b.mu.Unlock()
	if b.prepareHook != nil {
		b.prepareHook(r)
	}
	reply := &client.PrepareResponse{Readiness: client.Ready, Binding: browser.Binding{Lease: r.Lease, ViewID: fmt.Sprintf("view-%d", r.Lease.SlotOrdinal), ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: 1, ConversationID: "conversation-" + r.Lease.Identity.TaskID}}
	switch b.prepareFault {
	case "error":
		return nil, errors.New("private browser error")
	case "nil":
		return nil, nil
	case "lease":
		reply.Binding.Lease.SlotGeneration++
	case "document":
		reply.Binding.DocumentGeneration = 0
	case "owner":
		reply.Readiness = client.OwnerRequired
	case "sign-in":
		reply.Readiness = client.SignInRequired
	case "invalid":
		reply.Readiness = "invalid"
	}
	return reply, nil
}
func (*browserFixture) VerifySend(browser.VerifySendRequest) (*browser.SendVerification, error) {
	panic("unused fixture capability")
}
func (b *browserFixture) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.mu.Lock()
	b.sends++
	b.mu.Unlock()
	if b.sendHook != nil {
		b.sendHook(r)
	}
	reply := &client.SendResponse{Binding: r.Binding, Status: client.Submitted}
	switch b.sendFault {
	case "error":
		return nil, errors.New("private browser error")
	case "nil":
		return nil, nil
	case "binding":
		reply.Binding.DocumentGeneration++
	case "not-sent":
		reply.Status = client.NotSent
	case "unknown":
		reply.Status = client.SendUnknown
	case "invalid":
		reply.Status = "invalid"
	}
	return reply, nil
}
func (*browserFixture) Observe(browser.ObserveRequest) (*browser.ObserveResponse, error) {
	panic("unused fixture capability")
}
func (*browserFixture) Cancel(client.CancelRequest) (*client.CancelResponse, error) {
	panic("unused fixture capability")
}
func (*browserFixture) Dispose(client.DisposeRequest) (*client.DisposeResponse, error) {
	panic("unused fixture capability")
}
func (b *browserFixture) counts() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.prepares, b.sends
}

type resultFixture struct {
	calls   int
	hook    func(store.RetainRequest)
	fault   string
	payload []byte
	stored  map[string]store.RetainRequest
}

func (r *resultFixture) Retain(_ context.Context, request store.RetainRequest) (*store.RetainReceipt, error) {
	r.calls++
	r.payload = append([]byte(nil), request.Payload...)
	if r.stored == nil {
		r.stored = map[string]store.RetainRequest{}
	}
	r.stored[request.Binding.OperationID] = request
	if r.hook != nil {
		r.hook(request)
	}
	reply := &store.RetainReceipt{Binding: request.Binding, Result: request.Result, Bytes: len(request.Payload), Conversation: request.Conversation, Publication: publicationFixture()}
	switch r.fault {
	case "error":
		return nil, errors.New("private retention failure")
	case "nil":
		return nil, nil
	case "binding":
		reply.Binding.TaskEpoch++
	case "result":
		reply.Result.ID = "other"
	case "bytes":
		reply.Bytes++
	case "conversation":
		reply.Conversation.ProviderReplyID = "other"
	case "conversation-missing":
		reply.Conversation = conversation.Retained{}
	}
	return reply, nil
}

// Read answers what was retained; durableResultFixture scripts its faults.
func (r *resultFixture) Read(_ context.Context, q store.ResultRead) (*store.RetainRequest, error) {
	held, found := r.stored[q.Binding.OperationID]
	if !found || held.Binding != q.Binding || held.Result != q.Result || q.Publication != publicationFixture() {
		return nil, errors.New("fixture crossed reference")
	}
	return &held, nil
}
func (*resultFixture) Fence(context.Context) error { return nil }

const intentDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func route(n string) turn.TurnBinding {
	return turn.TurnBinding{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend", OwnerID: "owner", SessionID: "session", TaskID: "task-" + n, TaskEpoch: 17, ParticipantID: "participant-" + n, TurnID: "turn-" + n, OperationID: "operation-" + n, TurnGeneration: 3}
}
func owner(t *testing.T) (*Service, *journalFixture, *browserFixture, *resultFixture) {
	t.Helper()
	j, b, r := &journalFixture{}, &browserFixture{}, &resultFixture{}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: r, ResultBytesLimit: 256 * 1024, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, j, b, r
}
func admit(t *testing.T, s *Service, n string) *Handle {
	t.Helper()
	h, err := admitOn(s, context.Background(), route(n), intentDigest)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
func applyOK(t *testing.T, s *Service, h *Handle, c Change) *turn.Snapshot {
	t.Helper()
	view, err := applyOn(s, context.Background(), h, c)
	if err != nil {
		t.Fatal(err)
	}
	return view
}
func current(t *testing.T, h *Handle) (*admissioncontract.TaskBinding, error) {
	t.Helper()
	service, err := admissioncap.New(h)
	if err != nil {
		return nil, err
	}
	var got *admissioncontract.TaskBinding
	err = admissioncontract.New(service).WithCurrent(context.Background(), func(b *admissioncontract.TaskBinding) error { got = b; return nil })
	return got, err
}
func expectCurrent(t *testing.T, h *Handle, want bool) {
	t.Helper()
	got, err := current(t, h)
	if err != nil || (got != nil) != want {
		t.Fatalf("current=%+v err=%v want=%t", got, err, want)
	}
	if want && (got.OwnerID != h.fixed.OwnerID || got.TaskEpoch != h.fixed.TaskEpoch || got.ParticipantID != h.fixed.ParticipantID || got.TurnID != h.fixed.TurnID) {
		t.Fatal("fixed binding not preserved")
	}
}
func expectUnavailable(t *testing.T, h *Handle) {
	t.Helper()
	got, err := current(t, h)
	if err == nil || got != nil {
		t.Fatalf("positive from unsettled owner: %+v %v", got, err)
	}
	var f *admissioncontract.Failure
	if !errors.As(err, &f) || f.Code != "CHAT_ADMISSION_UNSETTLED" || f.Retry != "never" {
		t.Fatal("unsafe error", err)
	}
}
func prepared(t *testing.T, s *Service, h *Handle) turn.Binding {
	t.Helper()
	applyOK(t, s, h, Change{Action: Enqueue})
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	return view.Binding
}
func running(t *testing.T, s *Service, h *Handle) turn.Binding {
	t.Helper()
	b := prepared(t, s, h)
	if _, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "send-result"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Accept, Binding: b})
	applyOK(t, s, h, Change{Action: Delta, Binding: b, Sequence: 1})
	return b
}

func TestCurrentCallbackSerializesEntireDisclosureAgainstCancel(t *testing.T) {
	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	service, _ := admissioncap.New(h)
	contract := admissioncontract.New(service)
	entered, release := make(chan struct{}), make(chan struct{})
	readDone := make(chan error, 1)
	go func() {
		readDone <- contract.WithCurrent(context.Background(), func(b *admissioncontract.TaskBinding) error {
			if b == nil {
				return errors.New("missing current")
			}
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	started, cancelDone := make(chan struct{}), make(chan error, 1)
	go func() { close(started); _, err := cancelOn(s, context.Background(), h, "cancel"); cancelDone <- err }()
	<-started
	if j.count() != 1 {
		t.Fatal("cancel persisted inside final disclosure")
	}
	select {
	case err := <-cancelDone:
		t.Fatal("cancel crossed gate", err)
	default:
	}
	close(release)
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	if err := <-cancelDone; err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, false)
	if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, turn.Conflict) {
		t.Fatal("closed handle rebound", err)
	}
}

func TestKnownCurrentEntryHasNoPortIOAndPreservesConsumerError(t *testing.T) {
	s, j, b, r := owner(t)
	h := admit(t, s, "1")
	j.hook = func(repo.JournalWrite) { t.Fatal("journal IO in current gate") }
	b.prepareHook = func(client.PrepareRequest) { t.Fatal("browser IO in current gate") }
	r.hook = func(store.RetainRequest) { t.Fatal("retention IO in current gate") }
	consumer := errors.New("consumer policy")
	if err := h.WithCurrent(context.Background(), func(c *capability.CurrentTurn) error {
		if c == nil {
			t.Fatal("missing current")
		}
		return consumer
	}); !errors.Is(err, consumer) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.WithCurrent(ctx, func(*capability.CurrentTurn) error { t.Fatal("cancelled inspection"); return nil }); !errors.Is(err, Cancelled) {
		t.Fatal(err)
	}
}

func TestIntentCommitPrecedesEachEffectAndAdmissionRemainsWithdrawn(t *testing.T) {
	s, j, b, _ := owner(t)
	h := admit(t, s, "1")
	applyOK(t, s, h, Change{Action: Enqueue})
	b.prepareHook = func(r client.PrepareRequest) {
		expectUnavailable(t, h)
		if j.count() != 3 || j.writes[2].Entry.Effect != "prepare" || j.writes[2].Entry.After.Reservation != s.pending.entry.After.Reservation {
			t.Fatal("prepare before durable intent")
		}
		if r.Lease.Identity.TaskID != h.fixed.TaskID {
			t.Fatal("wrong lease")
		}
	}
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, true)
	b.sendHook = func(r client.SendRequest) {
		expectUnavailable(t, h)
		last := j.writes[len(j.writes)-1]
		if last.Entry.Effect != "send" || !last.Entry.After.SendIntent || r.IntentDigest != intentDigest || r.Prompt != "fixture private prompt" {
			t.Fatal("send before durable exact intent")
		}
	}
	view, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "lost-result")
	if err != nil || view.Phase != turn.Running || view.Accepted {
		t.Fatal("submitted equated with accepted", view, err)
	}
	expectCurrent(t, h, true)
	if _, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "lost-result"); !errors.Is(err, turn.Transition) {
		t.Fatal("repeated send", err)
	}
	if _, sends := b.counts(); sends != 1 {
		t.Fatal("native Send repeated")
	}
}

func TestJournalFailureStopsBrowserBeforeEffect(t *testing.T) {
	for _, operation := range []string{"prepare", "send"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, _ := owner(t)
			h := admit(t, s, "1")
			if operation == "send" {
				prepared(t, s, h)
			} else {
				applyOK(t, s, h, Change{Action: Enqueue})
			}
			prepares, sends := b.counts()
			j.fault = "error"
			var err error
			if operation == "send" {
				_, err = sendOn(s, context.Background(), h, "prompt", 1000, "lost")
			} else {
				_, err = prepareOn(s, context.Background(), 1000)
			}
			if !errors.Is(err, Unsettled) {
				t.Fatal(err)
			}
			p2, s2 := b.counts()
			if p2 != prepares || s2 != sends {
				t.Fatal("effect after unknown intent")
			}
			expectUnavailable(t, h)
		})
	}
}

func TestCancelledJournalReplyAndRevisionExhaustionFailClosed(t *testing.T) {
	t.Run("original handle replaced", commitCannotPublishAfterTheOriginalHandleIsReplaced)

	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	ctx, cancel := context.WithCancel(context.Background())
	j.hook = func(repo.JournalWrite) { cancel() }
	if _, err := applyOn(s, ctx, h, Change{Action: Enqueue}); !errors.Is(err, Cancelled) {
		t.Fatal(err)
	}
	expectUnavailable(t, h)
	s2, j2, _, _ := owner(t)
	h2 := admit(t, s2, "2")
	for _, revision := range []bool{false, true} {
		if revision {
			s2.revision = math.MaxUint64
			s2.fence = 0
		} else {
			s2.revision = 1
			s2.fence = math.MaxUint64
		}
		if _, err := applyOn(s2, context.Background(), h2, Change{Action: Enqueue}); !errors.Is(err, Unsettled) || j2.count() != 1 {
			t.Fatal("counter wrapped", err)
		}
	}
}

func TestCancelledAndOversizedInputRefusesBeforeAnyEffect(t *testing.T) {
	s, j, b, r := owner(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	writes := j.count()
	if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, make([]byte, s.deps.ResultBytesLimit+1)); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if r.calls != 0 || j.count() != writes {
		t.Fatal("unbounded retention input reached effect")
	}
	expectCurrent(t, h, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := applyOn(s, ctx, h, Change{Action: Delta, Binding: binding, Sequence: 2}); !errors.Is(err, Cancelled) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 0, "failure"); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, string([]byte{0xff}), 1000, "failure"); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "bad id"); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 0); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if j.count() != writes || r.calls != 0 {
		t.Fatal("invalid input performed IO")
	}
	if prepares, sends := b.counts(); prepares != 1 || sends != 1 {
		t.Fatal("invalid input performed browser IO")
	}
}

func TestUnknownSettlementJournalCannotRestorePositiveAfterKnownEffect(t *testing.T) {
	for _, operation := range []string{"prepare", "send", "finish", "cancel"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, r := owner(t)
			h := admit(t, s, "1")
			var binding turn.Binding
			switch operation {
			case "prepare":
				applyOK(t, s, h, Change{Action: Enqueue})
				b.prepareHook = func(client.PrepareRequest) { j.fault = "error" }
			case "send":
				binding = prepared(t, s, h)
				b.sendHook = func(client.SendRequest) { j.fault = "error" }
			case "finish":
				binding = running(t, s, h)
				r.hook = func(store.RetainRequest) { j.fault = "error" }
			case "cancel":
				j.fault = "error"
			}
			var err error
			switch operation {
			case "prepare":
				_, err = prepareOn(s, context.Background(), 1000)
			case "send":
				_, err = sendOn(s, context.Background(), h, "prompt", 1000, "failed")
			case "finish":
				_, err = finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer"))
			case "cancel":
				_, err = cancelOn(s, context.Background(), h, "cancel")
			}
			if !errors.Is(err, Unsettled) {
				t.Fatal(err)
			}
			expectUnavailable(t, h)
			writes := j.count()
			if _, err := cancelOn(s, context.Background(), h, "second-cancel"); !errors.Is(err, Unsettled) || j.count() != writes {
				t.Fatal("unknown settlement retried", err)
			}
		})
	}
}

func TestConstructorAndMissingCapabilitiesFailClosed(t *testing.T) {
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	j := &journalFixture{}
	for _, deps := range []Dependencies{{}, {Journal: j}, {Gate: gate.New()}, {Gate: gate.New(), Journal: j, Results: &resultFixture{}}, {Gate: gate.New(), Journal: j, Browser: &browserFixture{}}, {Gate: gate.New(), Journal: j, Browser: &browserFixture{}, Results: &resultFixture{}, ResultBytesLimit: 1024}} {
		if s, err := New(context.Background(), scope, deps); s != nil || !errors.Is(err, Invalid) {
			t.Fatal(s, err)
		}
	}
	if j.opened {
		t.Fatal("invalid constructor claimed journal")
	}
	if s, err := New(nil, scope, Dependencies{Gate: gate.New(), Journal: j}); s != nil || !errors.Is(err, Invalid) {
		t.Fatal(s, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, err := New(ctx, scope, Dependencies{Gate: gate.New(), Journal: j}); s != nil || !errors.Is(err, Cancelled) || j.opened {
		t.Fatal(s, err)
	}
	s, err := New(context.Background(), scope, Dependencies{Gate: gate.New(), Journal: j})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := New(context.Background(), scope, Dependencies{Gate: gate.New(), Journal: j}); again != nil || !errors.Is(err, Unsettled) {
		t.Fatal("duplicate journal owner", again, err)
	}
	binding := route("1")
	binding.ProfileID, binding.BackendGeneration = scope.ProfileID, scope.BackendGeneration
	h, err := admitOn(s, context.Background(), binding, intentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failed"); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	if _, err := finishOn(s, context.Background(), h, turn.Binding{}, turn.Result{}, nil); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	if j.count() != 1 {
		t.Fatal("missing capability performed IO")
	}
	expectCurrent(t, h, true)
}

func TestFreshJournalClaimCannotBeReplacedByCacheOrUnknownReply(t *testing.T) {
	for _, fault := range []string{"error", "nil", "scope", "revision"} {
		t.Run(fault, func(t *testing.T) {
			j := &journalFixture{openFault: fault}
			s, err := New(context.Background(), journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, Dependencies{Gate: gate.New(), Journal: j})
			if s != nil || !errors.Is(err, Unsettled) || !j.opened || j.count() != 0 {
				t.Fatal("unsafe owner from claim", s, err)
			}
		})
	}
}

func sendOn(s *Service, ctx context.Context, h *Handle, prompt string, deadline uint64, failureResultID string) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, Invalid
	}
	r, err := h.send(ctx, prompt, deadline, failureResultID)
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}

func prepareOn(s *Service, ctx context.Context, deadline uint64) (*browser.Binding, error) {
	r, err := s.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: deadline})
	if r == nil {
		return nil, err
	}
	return &r.Binding, err
}

func ownerOn(s *Service, ctx context.Context, binding browser.Binding) (turn.TurnBinding, error) {
	r, err := s.PreparedOwner(ctx, PreparedOwnerQuery{Binding: binding})
	if r == nil {
		return turn.TurnBinding{}, err
	}
	return r.Binding, err
}

func createOn(s *Service, ctx context.Context, input conversation.Input) (*Conversation, error) {
	return For(s).Create(ctx, input)
}

func followOn(s *Service, ctx context.Context, previous *Conversation, input conversation.Input) (*Conversation, error) {
	return For(s).Follow(ctx, previous, input)
}

func promoteOn(s *Service, ctx context.Context, h *Handle, input conversation.Input) (*Conversation, error) {
	return For(s).Promote(ctx, h, input)
}

func withdrawOn(s *Service, ctx context.Context, h *Handle) error {
	return For(s).Withdraw(ctx, h)
}

func freezeOn(s *Service, ctx context.Context) error {
	_, err := s.FreezeAdmissions(ctx, FreezeAdmissionsCommand{})
	return err
}

func commitCannotPublishAfterTheOriginalHandleIsReplaced(t *testing.T) {
	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	copy := *h
	j.hook = func(repo.JournalWrite) { s.handles[h.fixed.OperationID] = &copy }
	if _, err := h.transition(context.Background(), Change{Action: Enqueue}); err != Unsettled {
		t.Fatal("the late receipt published over another handle", err)
	}
	if s.handles[h.fixed.OperationID] != &copy || !s.unknown || s.revision != 1 || j.count() != 2 {
		t.Fatal("the old writer reclaimed its slot")
	}
}
