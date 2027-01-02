package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

// These are injected port fixtures around the REAL owner and Mutex gate. They
// prove source sequencing/races, not disk durability, DOM or native Computer IO.
type journalFixture struct {
	mu        sync.Mutex
	opened    bool
	scope     journal.Scope
	writes    []repoport.JournalWrite
	undone    int
	hook      func(repoport.JournalWrite)
	fault     string
	openFault string
}

func (j *journalFixture) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.opened {
		return nil, errors.New("fixture already owned")
	}
	j.opened, j.scope = true, s
	head := &repoport.JournalHead{
		Scope: s,
		Root: journal.Root{
			Device:   11,
			Inode:    23,
			OwnerUID: 501,
		},
	}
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
func (j *journalFixture) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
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
	reply := &repoport.JournalReceipt{Write: w}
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

// RetireJournal is unreached here: retirementJournal scripts it.
func (*journalFixture) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	panic("unused fixture capability")
}

type browserFixture struct {
	mu           sync.Mutex
	prepares     int
	sends        int
	prepareHook  func(browser.PrepareCommand)
	sendHook     func(browser.SendCommand)
	prepareFault string
	sendFault    string
}

func (b *browserFixture) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	b.mu.Lock()
	b.prepares++
	b.mu.Unlock()
	if b.prepareHook != nil {
		b.prepareHook(r)
	}
	reply := &clientport.PrepareResult{
		Readiness: clientport.Ready,
		Binding: turn.Binding{
			Reservation: r.Lease,
			Document: turn.Document{
				ViewID:             fmt.Sprintf("view-%d", r.Lease.Ordinal),
				ViewGeneration:     r.Lease.Generation,
				DocumentGeneration: 1,
				ConversationID:     "conversation-" + r.Lease.Identity.TaskID,
			},
		},
	}
	switch b.prepareFault {
	case "error":
		return nil, errors.New("private browser error")
	case "nil":
		return nil, nil
	case "lease":
		reply.Binding.Reservation.Generation++
	case "document":
		reply.Binding.Document.DocumentGeneration = 0
	case "owner":
		reply.Readiness = clientport.OwnerRequired
	case "sign-in":
		reply.Readiness = clientport.SignInRequired
	case "invalid":
		reply.Readiness = "invalid"
	}
	return reply, nil
}
func (*browserFixture) VerifySend(browser.VerifySendCommand) (*browser.SendVerification, error) {
	panic("unused fixture capability")
}
func (b *browserFixture) Send(r browser.SendCommand) (*clientport.SendResult, error) {
	b.mu.Lock()
	b.sends++
	b.mu.Unlock()
	if b.sendHook != nil {
		b.sendHook(r)
	}
	reply := &clientport.SendResult{
		Binding: r.Binding,
		Status:  clientport.Submitted,
	}
	switch b.sendFault {
	case "error":
		return nil, errors.New("private browser error")
	case "nil":
		return nil, nil
	case "binding":
		reply.Binding.Document.DocumentGeneration++
	case "not-sent":
		reply.Status = clientport.NotSent
	case "unknown":
		reply.Status = clientport.SendUnknown
	case "invalid":
		reply.Status = "invalid"
	}
	return reply, nil
}
func (*browserFixture) Observe(browser.ObserveCommand) (*browser.ObserveResponse, error) {
	panic("unused fixture capability")
}
func (b *browserFixture) counts() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.prepares, b.sends
}

type resultFixture struct {
	calls   int
	hook    func(repoport.RetainResultParams)
	fault   string
	payload []byte
	stored  map[string]repoport.RetainResultParams
}

func (r *resultFixture) RetainResult(_ context.Context, request repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	r.calls++
	r.payload = append([]byte(nil), request.Payload...)
	if r.stored == nil {
		r.stored = map[string]repoport.RetainResultParams{}
	}
	r.stored[request.Binding.OperationID] = request
	if r.hook != nil {
		r.hook(request)
	}
	reply := &repoport.RetainReceipt{
		Binding:      request.Binding,
		Result:       request.Result,
		Bytes:        len(request.Payload),
		Conversation: request.Conversation,
		Publication:  publicationFixture(),
	}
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

// ReadResult answers what was retained; durableResultFixture scripts its faults.
func (r *resultFixture) ReadResult(_ context.Context, q repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	held, found := r.stored[q.Binding.OperationID]
	if !found || held.Binding != q.Binding || held.Result != q.Result || q.Publication != publicationFixture() {
		return nil, errors.New("fixture crossed reference")
	}
	return &held, nil
}
func (*resultFixture) FenceResults(context.Context) error { return nil }

const intentDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func route(n string) turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         "fixture-profile",
		BackendGeneration: "fixture-backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task-" + n,
		TaskEpoch:         17,
		ParticipantID:     "participant-" + n,
		TurnID:            "turn-" + n,
		OperationID:       "operation-" + n,
		TurnGeneration:    3,
	}
}
func holder(t *testing.T) (*Capability, *journalFixture, *browserFixture, *resultFixture) {
	t.Helper()
	j, b, r := &journalFixture{}, &browserFixture{}, &resultFixture{}
	s, err := New(context.Background(), journal.Scope{
		ProfileID:         "fixture-profile",
		BackendGeneration: "fixture-backend",
	}, Deps{
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          b,
		Results:          r,
		ResultBytesLimit: 256 * 1024,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, j, b, r
}
func admit(t *testing.T, s *Capability, n string) *handle {
	t.Helper()
	h, err := admitOn(s, context.Background(), route(n), intentDigest)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
func applyOn(s *Capability, ctx context.Context, h *handle, next step) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, domain.ErrLifecycleInvalid
	}
	return h.transition(ctx, next)
}

func applyOK(t *testing.T, s *Capability, h *handle, next step) *turn.Snapshot {
	t.Helper()
	view, err := applyOn(s, context.Background(), h, next)
	if err != nil {
		t.Fatal(err)
	}
	return view
}
func current(t *testing.T, h *handle) (*admissionpeer.TaskBinding, error) {
	t.Helper()
	service, err := admissioncap.New(h)
	if err != nil {
		return nil, err
	}
	var got *admissionpeer.TaskBinding
	err = admissionpeer.New(service).WithCurrent(context.Background(), func(b *admissionpeer.TaskBinding) error { got = b; return nil })
	return got, err
}
func expectCurrent(t *testing.T, h *handle, want bool) {
	t.Helper()
	got, err := current(t, h)
	if err != nil || (got != nil) != want {
		t.Fatalf("current=%+v err=%v want=%t", got, err, want)
	}
	if want && (got.OwnerID != h.fixed.OwnerID || got.TaskEpoch != h.fixed.TaskEpoch || got.ParticipantID != h.fixed.ParticipantID || got.TurnID != h.fixed.TurnID) {
		t.Fatal("fixed binding not preserved")
	}
}
func expectUnavailable(t *testing.T, h *handle) {
	t.Helper()
	got, err := current(t, h)
	if err == nil || got != nil {
		t.Fatalf("positive from unsettled owner: %+v %v", got, err)
	}
	if !errors.Is(err, admissionpeer.Unsettled) {
		t.Fatal("unsafe error", err)
	}
}
func prepared(t *testing.T, s *Capability, h *handle) turn.Binding {
	t.Helper()
	applyOK(t, s, h, enqueue())
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	return view.Binding
}
func running(t *testing.T, s *Capability, h *handle) turn.Binding {
	t.Helper()
	b := prepared(t, s, h)
	if _, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "send-result"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, accept(b))
	applyOK(t, s, h, delta(b, 1))
	return b
}

func TestCancelledAndOversizedInputRefusesBeforeAnyEffect(t *testing.T) {
	s, j, b, r := holder(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	writes := j.count()
	if _, err := finishOn(s, context.Background(), h, binding, turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}, make([]byte, s.deps.ResultBytesLimit+1)); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(err)
	}
	if r.calls != 0 || j.count() != writes {
		t.Fatal("unbounded retention input reached effect")
	}
	expectCurrent(t, h, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := applyOn(s, ctx, h, delta(binding, 2)); !errors.Is(err, domain.ErrLifecycleCancelled) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 0, "failure"); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, string([]byte{0xff}), 1000, "failure"); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "bad id"); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 0); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(err)
	}
	if j.count() != writes || r.calls != 0 {
		t.Fatal("invalid input performed IO")
	}
	if prepares, sends := b.counts(); prepares != 1 || sends != 1 {
		t.Fatal("invalid input performed browser IO")
	}
}

func TestConstructorAndMissingCapabilitiesFailClosed(t *testing.T) {
	scope := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
	j := &journalFixture{}
	for _, deps := range []Deps{{}, {Journal: j}, {Gate: &sync.Mutex{}}, {
		Gate:    &sync.Mutex{},
		Journal: j,
		Results: &resultFixture{},
	}, {
		Gate:    &sync.Mutex{},
		Journal: j,
		Browser: &browserFixture{},
	}, {
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          &browserFixture{},
		Results:          &resultFixture{},
		ResultBytesLimit: 1024,
	}} {
		if s, err := New(context.Background(), scope, deps); s != nil || !errors.Is(err, domain.ErrLifecycleInvalid) {
			t.Fatal(s, err)
		}
	}
	if j.opened {
		t.Fatal("invalid constructor claimed journal")
	}
	if s, err := New(nil, scope, Deps{
		Gate:    &sync.Mutex{},
		Journal: j,
	}); s != nil || !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal(s, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, err := New(ctx, scope, Deps{
		Gate:    &sync.Mutex{},
		Journal: j,
	}); s != nil || !errors.Is(err, domain.ErrLifecycleCancelled) || j.opened {
		t.Fatal(s, err)
	}
	s, err := New(context.Background(), scope, Deps{
		Gate:    &sync.Mutex{},
		Journal: j,
	})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := New(context.Background(), scope, Deps{
		Gate:    &sync.Mutex{},
		Journal: j,
	}); again != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("duplicate journal owner", again, err)
	}
	binding := route("1")
	binding.ProfileID, binding.BackendGeneration = scope.ProfileID, scope.BackendGeneration
	h, err := admitOn(s, context.Background(), binding, intentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, domain.ErrLifecycleUnavailable) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failed"); !errors.Is(err, domain.ErrLifecycleUnavailable) {
		t.Fatal(err)
	}
	if _, err := finishOn(s, context.Background(), h, turn.Binding{}, turn.Result{}, nil); !errors.Is(err, domain.ErrLifecycleUnavailable) {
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
			s, err := New(context.Background(), journal.Scope{
				ProfileID:         "profile",
				BackendGeneration: "backend",
			}, Deps{
				Gate:    &sync.Mutex{},
				Journal: j,
			})
			if s != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || !j.opened || j.count() != 0 {
				t.Fatal("unsafe owner from claim", s, err)
			}
		})
	}
}

func sendOn(s *Capability, ctx context.Context, h *handle, prompt string, deadline uint64, failureResultID string) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, domain.ErrLifecycleInvalid
	}
	r, err := h.send(ctx, prompt, deadline, failureResultID)
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}

func prepareOn(s *Capability, ctx context.Context, deadline uint64) (*turn.Binding, error) {
	r, err := s.prepareNext(ctx, deadline)
	if r == nil {
		return nil, err
	}
	return &r.Binding, err
}

func createOn(s *Capability, ctx context.Context, input conversation.Input) (*liveConversation, error) {
	return s.createConversation(ctx, input, nil)
}

func followOn(s *Capability, ctx context.Context, previous *liveConversation, input conversation.Input) (*liveConversation, error) {
	return s.follow(ctx, previous, input)
}

// promoteOn promotes as a consumer with no check of its own left.
func promoteOn(s *Capability, ctx context.Context, h *handle, input conversation.Input) (*liveConversation, error) {
	return promoteAuthorized(ctx, s, h, input, sendPermitted)
}

func withdrawOn(_ *Capability, ctx context.Context, h *handle) error {
	return h.Withdraw(ctx)
}

func freezeOn(s *Capability, ctx context.Context) error {
	return s.FreezeAdmissions(ctx)
}

var portSentinels = []error{capabilityport.ErrBusy, capabilityport.ErrFull, clientport.ErrNotHandedOut}

// classedAs checks that err is original and, of the port's sentinels, only want.
func classedAs(t *testing.T, err, original, want error) {
	t.Helper()
	var code domain.LifecycleCode
	if !errors.Is(err, original) || err.Error() != original.Error() || errors.As(original, &code) && !errors.As(err, &code) {
		t.Fatal("the original error was lost", err, original)
	}
	for _, sentinel := range portSentinels {
		if errors.Is(err, sentinel) != (sentinel == want) {
			t.Fatal("classed as", sentinel, err)
		}
	}
}

func authorizedConversation(t *testing.T, s *Capability, ctx context.Context, i conversation.Input, a capabilityport.SendAuthorization, direct bool) (*liveConversation, error) {
	t.Helper()
	if direct {
		return createAuthorized(s, ctx, i, a)
	}
	return promoteAuthorized(ctx, s, admit(t, s, "1"), i, a)
}

// stageConversation binds the guard before confirmation.
func stageConversation(ctx context.Context, s *Capability, h *handle, i conversation.Input, a capabilityport.SendAuthorization) (*liveConversation, error) {
	staged, err := h.Stage(ctx, capabilityport.StageParams{
		Input:         i,
		Authorization: a,
	})
	c, _ := staged.(*liveConversation)
	return c, err
}

// keepPromotion is a consumer whose own checks still hold after the write.
func keepPromotion() bool { return true }

// promoteAuthorized is a consumer with no check of its own left: both steps.
func promoteAuthorized(ctx context.Context, s *Capability, h *handle, i conversation.Input, a capabilityport.SendAuthorization) (*liveConversation, error) {
	c, err := stageConversation(ctx, s, h, i, a)
	if err != nil {
		return nil, err
	}
	if err := c.Confirm(ctx, keepPromotion); err != nil {
		return nil, err
	}
	return c, nil
}

// createAuthorized keeps the operation's value shape for the cases: a refused
// queueing still owns its conversation.
func createAuthorized(s *Capability, ctx context.Context, input conversation.Input, authorization capabilityport.SendAuthorization) (*liveConversation, error) {
	live, err := s.CreateAuthorized(ctx, capabilityport.CreateAuthorizedParams{
		Input:         input,
		Authorization: authorization,
	})
	out, _ := live.(*liveConversation)
	if out == nil && err == nil {
		panic("no conversation without a refusal")
	}
	return out, err
}

func cancelOn(s *Capability, ctx context.Context, h *handle, resultID string) (*turn.Snapshot, error) {
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		after, err := q.Cancel(h.fixed.Identity(), resultID)
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    "cancel",
			Before:  before,
			After:   after,
			Closed:  true,
		}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &m.entry.After, nil
}
