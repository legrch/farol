package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// The registry's own tests run over scripted conversations. The account
// authorization runs in the actual Chat lifecycle, browser adapter, result store
// and account owner; journal publication and the physical browser are scripted.

// scriptedLive is one live conversation that answers what a test wants. step runs
// inside every call, named after it.
type scriptedLive struct {
	name string
	err  error
	step func(ctx context.Context, call string)
	sent int
	// state is what WithConversation shows, under the conversation's own name.
	state conversation.State
}

func scriptedAdmission(binding turn.TurnBinding) *scriptedLive {
	return &scriptedLive{state: conversation.State{Binding: binding}}
}

func (l *scriptedLive) Admission() *turn.TurnBinding {
	binding := l.state.Binding
	return &binding
}

func (l *scriptedLive) run(ctx context.Context, call string) error {
	if l.step != nil {
		l.step(ctx, call)
	}
	return l.err
}

func (l *scriptedLive) Send(ctx context.Context, _ uint64) error {
	l.sent++
	return l.run(ctx, "send")
}

func (l *scriptedLive) Observe(ctx context.Context, _ uint64) error { return l.run(ctx, "observe") }

func (l *scriptedLive) Result(ctx context.Context) (*conversation.Result, error) {
	if err := l.run(ctx, "result"); err != nil {
		return nil, err
	}
	return &conversation.Result{
		Binding:  l.state.Binding,
		ResultID: l.name,
	}, nil
}

func (l *scriptedLive) AcknowledgeResult(ctx context.Context, params capabilityport.AcknowledgeResultParams) error {
	if params.Binding != l.state.Binding {
		return domain.ErrTurnCorrelation
	}
	return l.run(ctx, "acknowledge")
}

// scriptedChats admits scripted conversations. Without live it admits none.
type scriptedChats struct {
	live      capabilityport.LiveConversation
	err       error
	calls     []string
	inputs    []conversation.Input
	previous  capabilityport.LiveConversation
	authorize capabilityport.SendAuthorization
	admitting func()

	prepared   *turn.TurnBinding
	prepareErr error
	preparing  func()
}

func (c *scriptedChats) admit(call string, input conversation.Input) (capabilityport.LiveConversation, error) {
	c.calls = append(c.calls, call)
	c.inputs = append(c.inputs, input)
	if live, ok := c.live.(*scriptedLive); ok {
		live.state.Binding = input.Binding
	}
	if c.admitting != nil {
		c.admitting()
	}
	return c.live, c.err
}

func (c *scriptedChats) Create(_ context.Context, input conversation.Input) (capabilityport.LiveConversation, error) {
	return c.admit("create", input)
}

func (c *scriptedChats) CreateAuthorized(_ context.Context, params capabilityport.CreateAuthorizedParams) (capabilityport.LiveConversation, error) {
	c.authorize = params.Authorization
	return c.admit("authorized", params.Input)
}

func (c *scriptedChats) Follow(_ context.Context, params capabilityport.FollowParams) (capabilityport.LiveConversation, error) {
	c.previous = params.Previous
	return c.admit("follow", params.Input)
}

func (c *scriptedChats) PrepareNext(context.Context, uint64) (*turn.TurnBinding, error) {
	if c.preparing != nil {
		c.preparing()
	}
	return c.prepared, c.prepareErr
}

// scriptedConsent captures a new value for each start and binds a guard that
// allows every Send.
type scriptedConsent struct {
	silent   bool
	mute     bool
	bindErr  error
	captured []*int
	bound    []capabilityport.BindParams
}

func (c *scriptedConsent) Capture(context.Context, capabilityport.CaptureModelParams) (capabilityport.CapturedModel, error) {
	if c.silent {
		return nil, nil
	}
	captured := new(int)
	c.captured = append(c.captured, captured)
	return captured, nil
}

func (c *scriptedConsent) Bind(cmd capabilityport.BindParams) (capabilityport.SendGuard, error) {
	if c.mute || c.bindErr != nil {
		return nil, c.bindErr
	}
	c.bound = append(c.bound, cmd)
	return allowed{}, nil
}

type allowed struct{}

func (allowed) Authorize(context.Context, capabilityport.SendCurrent) error { return nil }

// willing resolves and approves whatever it is asked.
type willing struct{}

func (willing) Resolve(params capabilityport.ResolveParams) (*selection.Capture, error) {
	return &selection.Capture{
		Selection: selection.Selection{
			AccountID: params.AccountID,
			ModelID:   "model",
		},
		Resolution: selection.ModelResolution{TranslationID: "translation"},
		Required:   selection.RequiredControls{Model: true},
	}, nil
}

func (willing) Open(capabilityport.OpenParams) (capabilityport.AccountOwner, error) {
	return willing{}, nil
}

func (willing) Approve(context.Context, capabilityport.ApproveParams) (capabilityport.AccountGrant, error) {
	return willing{}, nil
}

func (willing) WithCurrent(_ context.Context, _ capabilityport.WithCurrentParams, inspect func(account.Approval) error) error {
	return inspect(account.Approval{})
}

// triedGate is a gate that a test can try.
type triedGate struct {
	sync.Mutex
}

type turnIDs struct {
	minted int
	fixed  string
}

func (m *turnIDs) NewID() (string, error) {
	if m.fixed != "" {
		return m.fixed, nil
	}
	m.minted++
	return fmt.Sprintf("id-%d", m.minted), nil
}

// registry is one capability over scripted conversations. Its IDs count up.
type registry struct {
	*Capability
	chats   *scriptedChats
	consent *scriptedConsent
	// gate is the registry's own.
	gate *triedGate
}

func newRegistry(t *testing.T) *registry {
	t.Helper()
	r := &registry{
		chats:   &scriptedChats{live: &scriptedLive{name: "first"}},
		consent: &scriptedConsent{},
		gate:    &triedGate{},
	}

	var err error
	r.Capability, err = New(Deps{
		Conversations:     r.chats,
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		Resolver:          willing{},
		Owners:            willing{},
		Consent:           r.consent,
		Clock:             &accountClock{now: 1},
		Gate:              r.gate,
		Pages:             &triedGate{},
		IDs:               &turnIDs{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// admitted is what an admission named.
type admitted struct {
	Handle  string
	Binding turn.TurnBinding
}

func (r *registry) create(t *testing.T, operation string) admitted {
	t.Helper()
	createResult, err := r.Create(context.Background(), capabilityport.NewTurn{
		OperationID: operation,
		SessionID:   "session",
	})
	if err != nil {
		t.Fatal(err)
	}
	handle, binding := createResult.Handle, createResult.Binding
	return admitted{handle, binding}
}

func (r *registry) start(t *testing.T, operation string) *capabilityport.StartedTurn {
	t.Helper()
	out, err := r.Start(context.Background(), started(operation))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func started(operation string) capabilityport.TurnStart {
	return capabilityport.TurnStart{
		OperationID: operation,
		SessionID:   "session",
		Observation: approval.AccountObservation{PrincipalKey: "principal"},
	}
}

// free fails the test while the registry's gate is held.
func (r *registry) free(t *testing.T, during string) {
	t.Helper()
	if !r.gate.TryLock() {
		t.Error("the registry was held during", during)
		return
	}
	r.gate.Unlock()
}

type accountClock struct {
	now uint64
}

func (c *accountClock) NowMillis() uint64 { return c.now }

func accountSnapshot() approval.AccountObservation {
	return approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
}

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{
	Device:   1,
	Inode:    3,
	OwnerUID: 501,
}

type chatJournal struct {
	revision uint64
	entries  []repoport.JournalEntry
	fail     string
	after    func(string)
}

func (j *chatJournal) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Scope: s,
		Root:  chatRoot,
	}, nil
}

func (j *chatJournal) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	// The cancel of a preparation that was not handed out takes its place.
	undoes := w.Entry.Kind == "cancel" && w.Revision == j.revision && j.entries[len(j.entries)-1].Effect == "prepare"
	if w.PreviousRevision != j.revision && !undoes {
		return nil, errors.New("controlled revision conflict")
	}
	j.revision = w.Revision
	j.entries = append(j.entries, w.Entry)
	if j.after != nil {
		j.after(string(w.Entry.Kind))
	}
	if string(w.Entry.Kind) == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &repoport.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*chatJournal) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type chatClock struct{}

func (chatClock) NowMillis() uint64 { return 1 }

type chatPhysical struct {
	account       approval.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	// prepared is the conversation the last prepared page shows.
	prepared   string
	verifyHook func()
	// unsent: no desktop is given a command.
	unsent bool
}

func (p *chatPhysical) Exchange(_ context.Context, c browser.Command) (browser.Reply, error) {
	if p.unsent {
		return nil, clientport.ErrNotHandedOut
	}
	switch r := c.(type) {
	case browser.PrepareCommand:
		p.prepares++
		view := "view"
		if p.distinctViews {
			view = fmt.Sprintf("view-%d", r.Lease.Ordinal)
		}
		state, cid := "home", ""
		if r.Target.Mode == "owned-saved" {
			state, cid = "bound", r.Target.ConversationID
		}
		p.prepared = cid
		return browser.PreparedReply{
			Readiness: "ready",
			Saved:     state == "bound",
			Binding: turn.Binding{
				Reservation: r.Lease,
				Document: turn.Document{
					ProviderState:      turn.ProviderState(state),
					ViewID:             view,
					ViewGeneration:     r.Lease.Generation,
					DocumentGeneration: r.Lease.Generation,
					ConversationID:     cid,
				},
			},
		}, nil
	case browser.VerifySendCommand:
		if p.verifyHook != nil {
			p.verifyHook()
		}
		fact := func(value string) selection.ControlFact {
			return selection.ControlFact{
				Value:   value,
				Literal: value,
				Source:  "public-control",
			}
		}
		connector := selection.ControlFact{Source: "unknown"}
		if r.Requested.ToolsEnabled {
			connector = fact(r.Requested.ConnectorID)
		}
		return browser.VerifiedReply{Verification: browser.SendVerification{
			Account:  p.account,
			Binding:  r.Binding,
			Pinned:   r.Requested,
			Required: r.Required,
			Observed: selection.Facts{
				Model:            fact(r.Requested.ModelID),
				Effort:           fact(r.Requested.Effort),
				Mode:             fact(r.Requested.Mode),
				Connector:        connector,
				ObservedAtMillis: 1,
			},
			IntentDigest:       r.IntentDigest,
			EvidenceID:         "proof-" + r.Binding.Reservation.Identity.OperationID,
			PreviousUserTurnID: r.PreviousUserTurnID,
			PreviousReplyID:    r.PreviousReplyID,
		}}, nil
	case browser.SendCommand:
		p.sends++
		return browser.SentReply{
			Binding:        r.Binding,
			VerificationID: r.Verification.EvidenceID,
			Status:         "submitted",
		}, nil
	case browser.ObserveCommand:
		p.observes++
		e := browser.Observation{
			Binding:          r.Binding,
			Sequence:         r.AfterSequence + 1,
			ObservedAtMillis: 1,
			UserTurnID:       "user-" + r.Binding.Reservation.Identity.TurnID,
			ReplyID:          "reply-" + r.Binding.Reservation.Identity.TurnID,
		}
		switch r.AfterSequence {
		case 0:
			e.Kind = "accepted"
			if r.Binding.Document.ProviderState == "home" {
				e.ProviderConversationID = "conversation-" + r.Binding.Reservation.Identity.TaskID
			}
		case 1:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "first", "Useful before tool. "
		case 2:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "after", "Continued after read."
		case 3:
			e.Kind = "completed"
		case 4:
			e.Kind = "quiescent"
		default:
			return browser.ObserveResponse{}, nil
		}
		return browser.ObserveResponse{Events: []browser.Observation{e}}, nil
	default:
		return nil, errors.New("unexpected controlled browser command")
	}
}

type chatFixture struct {
	service  *lifecyclecap.Capability
	records  *chatJournal
	physical *chatPhysical
}

func newChatFixture(t *testing.T) *chatFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatFixtureGate(t, ctx, &sync.Mutex{})
}

func newChatFixtureGate(t *testing.T, ctx context.Context, holder owner.Gate) *chatFixture {
	t.Helper()
	scope := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
	physical := &chatPhysical{}
	adapter, err := browserclient.New(ctx, browserclient.Scope{
		ProfileID:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, physical, chatClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := memoryresults.New(ctx, chatRoot, scope, resultrepo.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	records := &chatJournal{}
	service, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             holder,
		Journal:          records,
		Browser:          adapter,
		Results:          retained,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &chatFixture{
		service:  service,
		records:  records,
		physical: physical,
	}
}

func (f *chatFixture) follow(ctx context.Context, previous capabilityport.LiveConversation, input conversation.Input) (capabilityport.LiveConversation, error) {
	return f.service.Follow(ctx, capabilityport.FollowParams{
		Previous: previous,
		Input:    input,
	})
}

func finishTurn(t *testing.T, h capabilityport.LiveConversation) *conversation.Result {
	t.Helper()
	ctx := context.Background()
	for range 4 {
		if err := h.Observe(ctx, 10000); err != nil {
			t.Fatal("injected acceptance/completion observation", err)
		}
	}
	r, err := h.Result(ctx)
	if err != nil || r == nil || !r.Complete || r.Acknowledged || r.Outcome != "completed" || r.ProviderConversationID == "" {
		t.Fatal("completed result before ACK", r, err)
	}
	if err := acknowledgeOn(ctx, h, r.ResultID); err != nil {
		t.Fatal("business result ACK", err)
	}
	if err := h.Observe(ctx, 10000); err != nil {
		t.Fatal("injected quiescence/settlement", err)
	}
	if err := h.WithConversation(ctx, func(s conversation.State) error {
		if !s.DeliveryAcknowledged || !s.LifecycleSettled || !s.Released || !s.FollowReady {
			t.Fatal("Follow before actual ACK/settlement/release", s)
		}
		return nil
	}); err != nil {
		t.Fatal("settled first turn", err)
	}
	return r
}

func assertRefusedSend(t *testing.T, f *chatFixture, h capabilityport.LiveConversation, binding turn.TurnBinding, sends int) {
	t.Helper()
	ctx := context.Background()
	r, err := h.Result(ctx)
	if err != nil || r == nil || r.Binding != binding || r.Outcome != "failed" || r.Code != "SEND_NOT_SENT" || r.Complete || r.Acknowledged || f.physical.sends != sends {
		t.Fatal("known final refusal or physical Send count changed", r, f.physical.sends, err)
	}
	if sends == 0 && (r.ProviderConversationID != "" || r.ProviderUserTurnID != "" || r.ProviderReplyID != "" || r.Text != "") {
		t.Fatal("never-sent result invented provider output", r)
	}
	entries, prepares, observes := len(f.records.entries), f.physical.prepares, f.physical.observes
	// This explicit prohibited replay probe must refuse locally, with no new
	// verification, journal write or Exchange Send. It is not a provider retry.
	err = h.Send(ctx, 10000)
	if err == nil || f.physical.sends != sends || f.physical.prepares != prepares || f.physical.observes != observes || len(f.records.entries) != entries {
		t.Fatal("known refusal admitted a replay", err)
	}
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capabilityport.LiveConversation, resultID string) error {
	return c.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  *c.Admission(),
		ResultID: resultID,
	})
}

func (l *scriptedLive) WithConversation(ctx context.Context, inspect func(conversation.State) error) error {
	if err := l.run(ctx, "state"); err != nil {
		return err
	}
	state := l.state
	state.ProviderConversationID = l.name
	return inspect(state)
}

func (l *scriptedLive) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	if err := l.run(ctx, "events"); err != nil {
		return nil, err
	}
	return []stream.Frame{{Sequence: after + 1}}, nil
}

func (l *scriptedLive) AcknowledgeFrame(ctx context.Context, _ uint64) (stream.AckStatus, error) {
	return "taken", l.run(ctx, "frame")
}
