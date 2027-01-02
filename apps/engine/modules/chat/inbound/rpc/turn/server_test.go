package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	turncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// Controlled composition: the actual Chat lifecycle, browser adapter, result
// store, model resolver, account owner and model policy run; journal publication
// and the physical browser boundary are scripted. This is not native storage,
// DOM, installed-provider or delivery acceptance.

// newTurns composes the live turns and the service over them as boot does, but
// over a fixed account clock and what a test chooses.
func newTurns(service *lifecyclecap.Capability, peer wire.Context, holder string, choose ...func(*turncap.Deps)) (*turncap.Capability, turns, error) {
	parts := turncap.Deps{
		Conversations:     service,
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		OwnerID:           holder,
		Resolver:          selectioncap.New(),
		Owners:            approvalcap.Owners{},
		Consent:           consentcap.New(modelclient.Client{}),
		Clock:             &accountClock{now: 1},
		IDs:               identityclient.New(envelope.NewID),
		Gate:              &sync.Mutex{},
		Pages:             &sync.Mutex{},
	}
	for _, change := range choose {
		change(&parts)
	}
	live, err := turncap.New(parts)
	if err != nil {
		return nil, nil, err
	}
	turns, err := turnsvc.New(turnsvc.Deps{Turns: live})
	return live, turns, err
}

// served are the methods over turns and their steps, and what they were opened from, as boot opens
// them.
func served(t *testing.T, turns turns) (map[string]rpc.Method, map[string]envelope.Method) {
	t.Helper()
	server := connect.NewServer()
	New(turns).Register(server)
	opened, err := rpc.Bind(server, invocation.Name,
		chatv1connect.TurnServiceStartProcedure, chatv1connect.TurnServiceCreateProcedure, chatv1connect.TurnServiceObserveProcedure,
		chatv1connect.TurnServiceStateProcedure, chatv1connect.TurnServiceResultProcedure, chatv1connect.TurnServiceEventsProcedure,
		chatv1connect.TurnServiceAcknowledgeResultProcedure, chatv1connect.TurnServiceAcknowledgeFrameProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return opened, Methods(opened)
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

// startModel is the configured policy and compiled browser profile every
// controlled start uses.
func startModel() wire.ChatStart {
	low, standard := "low", "standard"
	return wire.ChatStart{
		Policy: wire.ChatModelPolicy{
			DefaultHarness: "browser",
			Harnesses: []wire.ChatHarnessPolicy{{
				Name:         "browser",
				DefaultModel: "chatgpt",
				Models: []wire.ChatConfiguredModel{{
					Alias:         "chatgpt",
					Model:         "controlled-model",
					DefaultEffort: &low,
				}},
			}},
		},
		Requested: wire.ChatModelRequest{
			Effort: &low,
			Mode:   &standard,
		},
		Profiles: []wire.ChatBrowserModelProfile{{
			Id:            "configured",
			Executor:      "browser",
			RuntimeModel:  "controlled-model",
			ModelId:       "controlled-model",
			DefaultEffort: "low",
			Mode:          "standard",
			Efforts: []wire.ChatModelEffort{{
				Requested: "low",
				Resolved:  "low",
			}},
			Required: wire.BrowserRequiredControls{
				Model:  true,
				Effort: true,
				Mode:   true,
			},
		}},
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
	verifyHook    func()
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
	opened   map[string]rpc.Method
	methods  map[string]envelope.Method
	turns    turns
	live     *turncap.Capability
	facade   *conversationpeer.Server
	shared   *conversationpeer.Turns
	records  *chatJournal
	physical *chatPhysical
	// minted holds every identity the service asked for.
	minted *[]string
}

// held is one retained turn as a test drives it: its handle and the service of
// the turns.
type held struct {
	ID      string
	Binding turn.TurnBinding
	turns   turns
	live    *turncap.Capability
}

func (h held) Send(ctx context.Context) error {
	_, err := h.live.Send(ctx, h.ID)
	return err
}

func (h held) Observe(ctx context.Context, deadline uint64) error {
	return h.turns.ObserveTurn(ctx, turnsvc.ObserveTurnCommand{
		Handle:         h.ID,
		DeadlineMillis: deadline,
	})
}

func (h held) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	out, err := h.turns.ReadEvents(ctx, turnsvc.ReadEventsQuery{
		Handle: h.ID,
		After:  after,
	})
	if err != nil {
		return nil, err
	}
	return out.Frames, nil
}

func (h held) Result(ctx context.Context) (*conversation.Result, error) {
	out, err := h.turns.ReadTurn(ctx, turnsvc.ReadTurnQuery{Handle: h.ID})
	if err != nil {
		return nil, err
	}
	return &out.Result, nil
}

func (h held) State(ctx context.Context) (conversation.State, error) {
	out, err := h.turns.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: h.ID})
	if err != nil {
		return conversation.State{}, err
	}
	return out.State, nil
}

func (h held) Acknowledge(ctx context.Context, resultID string) error {
	return h.turns.AcknowledgeTurn(ctx, turnsvc.AcknowledgeTurnCommand{
		Handle:   h.ID,
		ResultID: resultID,
	})
}

// wire is the turn as the desktop names it.
func (h held) wire(t *testing.T) wire.ChatHandle {
	t.Helper()
	return shown[wire.ChatHandle](t, handle(h.ID, h.Binding))
}

func (f *chatFixture) get(id string) (held, error) {
	out, err := f.turns.ReadTurnState(context.Background(), turnsvc.ReadTurnStateQuery{Handle: id})
	if err != nil {
		return held{}, err
	}
	return held{
		ID:      id,
		Binding: out.Binding,
		turns:   f.turns,
		live:    f.live,
	}, nil
}

// staged is a turn that the contract admits beside the wire and does not queue.
func (f *chatFixture) staged(t *testing.T, input conversationpeer.Input) *conversationpeer.Handle {
	t.Helper()
	ctx := context.Background()
	admitted, err := f.facade.AdmitReadIntent(ctx, input.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	live, err := f.facade.StageReadIntent(ctx, admitted, input, func(ctx context.Context, current *conversationpeer.SendCurrent) error {
		return current.WithCurrent(ctx, func(*conversationpeer.Binding) error { return nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	return live
}

// page gives the turn its page and does not send it: its caller leaves once the
// page is there, so the message still waits.
func (f *chatFixture) page(t *testing.T, id string) {
	t.Helper()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	after, prepares := f.records.after, f.physical.prepares
	defer func() { f.records.after = after }()
	f.records.after = func(kind string) {
		if kind == "prepared" {
			leave()
		}
	}
	sent, err := f.live.Send(ctx, id)
	if err != nil || sent || f.physical.prepares != prepares+1 {
		t.Fatal("prepare", sent, err, f.physical.prepares)
	}
}

func newChatFixture(t *testing.T, choose ...func(*turncap.Deps)) *chatFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatFixtureGate(t, ctx, &sync.Mutex{}, choose...)
}

func newChatFixtureGate(t *testing.T, ctx context.Context, holder owner.Gate, choose ...func(*turncap.Deps)) *chatFixture {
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
	minted := &[]string{}
	choose = append(choose, func(parts *turncap.Deps) {
		ids := parts.IDs
		parts.IDs = identityclient.New(func() (string, error) {
			id, err := ids.NewID()
			*minted = append(*minted, id)
			return id, err
		})
	})
	live, turns, err := newTurns(service, wire.Context{
		ProfileId:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, "owner", choose...)
	if err != nil {
		t.Fatal(err)
	}
	facade := conversationpeer.New(service)
	opened, methods := served(t, turns)
	return &chatFixture{
		opened:   opened,
		methods:  methods,
		turns:    turns,
		live:     live,
		minted:   minted,
		facade:   facade,
		shared:   conversationpeer.NewTurns(live),
		records:  records,
		physical: physical,
	}
}

func chatInput(tools bool) wire.ChatCreate {
	chosen := wire.BrowserSelection{
		Provider:     "farol",
		Alias:        "chatgpt",
		AccountId:    "controlled-account",
		ModelId:      "controlled-model",
		Effort:       "low",
		Mode:         "standard",
		ToolsEnabled: tools,
	}
	if tools {
		chosen.ConnectorId = "connector"
		chosen.ConnectorGrantId = "grant"
	}
	return wire.ChatCreate{
		Required: wire.BrowserRequiredControls{
			Model:     true,
			Effort:    true,
			Mode:      true,
			Connector: tools,
		},
		SessionId: "session",
		Prompt:    "Controlled useful conversation",
		Selection: chosen,
		Resolution: wire.BrowserResolution{
			RequestedAlias:    "chatgpt",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			ConfigSHA256:      strings.Repeat("a", 64),
			TranslationId:     "configured",
			Resolved:          chosen,
		},
	}
}

// admitted creates a turn over the wire, sends it and reads it until its first
// useful text.
func (f *chatFixture) admitted(t *testing.T, operation string, input wire.ChatCreate) held {
	t.Helper()
	ctx := context.Background()
	h, err := f.create(ctx, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	f.page(t, h.HandleId)
	actual, err := f.get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err = actual.Send(ctx); err != nil {
		t.Fatal("send", err)
	}
	for n := 0; n < 2; n++ {
		if err = actual.Observe(ctx, 10000); err != nil {
			t.Fatal("observe before tool", err)
		}
	}
	frames, err := actual.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.completed") {
			t.Fatal("premature completion")
		}
		if strings.Contains(string(frame.Data), "response.output_text.delta") && strings.Contains(string(frame.Data), "Useful before tool") {
			useful = true
		}
	}
	if !useful {
		t.Fatal("missing useful text before terminal")
	}
	return actual
}

func (f *chatFixture) finish(t *testing.T, h held) *conversation.Result {
	t.Helper()
	ctx := context.Background()
	for n := 0; n < 2; n++ {
		if err := h.Observe(ctx, 10000); err != nil {
			t.Fatal("observe after tool", err)
		}
	}
	reply, err := h.Result(ctx)
	if err != nil || !reply.Complete || reply.Acknowledged {
		t.Fatal("result", reply, err)
	}
	if err = h.Acknowledge(ctx, reply.ResultID); err != nil {
		t.Fatal("result ACK", err)
	}
	if err = h.Observe(ctx, 10000); err != nil {
		t.Fatal("quiescence", err)
	}
	return reply
}

// retained counts the turns a caller can reach: an identity that was never
// retained as a handle is refused.
func (f *chatFixture) retained() int {
	n := 0
	for _, id := range *f.minted {
		if _, err := f.turns.ReadTurnState(context.Background(), turnsvc.ReadTurnStateQuery{Handle: id}); !errors.Is(err, capabilityport.ErrHandleRefused) {
			n++
		}
	}
	return n
}

func (f *chatFixture) count(kind string) int {
	n := 0
	for _, e := range f.records.entries {
		if string(e.Kind) == kind {
			n++
		}
	}
	return n
}

type chatStartFixture struct {
	*chatFixture
	clock         *accountClock
	consents      *recordedConsent
	models        *recordedModels
	verifications int
	verify        func()
}

// recordedConsent keeps the captures that the consent beneath it made.
type recordedConsent struct {
	turncap.Consent
	captured []capabilityport.CapturedModel
}

func (r *recordedConsent) Capture(ctx context.Context, cmd capabilityport.CaptureModelParams) (capabilityport.CapturedModel, error) {
	captured, err := r.Consent.Capture(ctx, cmd)
	if captured != nil {
		r.captured = append(r.captured, captured)
	}
	return captured, err
}

// recordedModels keeps every mapping the consent asked for, with the approval and
// the observation it asked under. The first of a capture is what it keeps.
type recordedModels struct {
	clientport.BrowserModels
	mutex sync.Mutex
	asked []correlation
}

type correlation struct {
	approval    account.Approval
	observation approval.AccountObservation
	model       clientport.BrowserModel
}

func (r *recordedModels) Correlate(params clientport.CorrelateParams) (clientport.BrowserModel, error) {
	out, err := r.BrowserModels.Correlate(clientport.CorrelateParams{
		Capture:     params.Capture,
		Approval:    params.Approval,
		Observation: params.Observation,
		NowMillis:   params.NowMillis,
	})
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.asked = append(r.asked, correlation{params.Approval, params.Observation, out})
	return out, err
}

// consentCapture is what these tests ask of a capture that consent made. The
// type itself is private to it.
type consentCapture interface {
	Dispatch(consentcap.DispatchParams) (func() error, error)
}

// capture is the n-th capture of the starts, counted from the first.
func (r *recordedConsent) capture(t *testing.T, n int) consentCapture {
	t.Helper()
	if n >= len(r.captured) {
		t.Fatal("no such capture", n, len(r.captured))
	}
	captured, ok := r.captured[n].(consentCapture)
	if !ok || reflect.TypeOf(captured).String() != "*consent.capturedModel" || reflect.ValueOf(captured).IsNil() {
		t.Fatal("ordinary startup retained another capture", r.captured[n])
	}
	return captured
}

func newChatStartFixture(t *testing.T, choose ...func(*turncap.Deps)) *chatStartFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatStartFixtureGate(t, ctx, &sync.Mutex{}, choose...)
}

func newChatStartFixtureGate(t *testing.T, ctx context.Context, holder owner.Gate, choose ...func(*turncap.Deps)) *chatStartFixture {
	t.Helper()
	f := &chatStartFixture{
		clock:    &accountClock{now: 1},
		consents: &recordedConsent{},
		models:   &recordedModels{BrowserModels: modelclient.Client{}},
	}
	choose = append([]func(*turncap.Deps){func(d *turncap.Deps) { d.Consent = consentcap.New(f.models) }}, choose...)
	choose = append(choose, func(d *turncap.Deps) {
		d.Clock = f.clock
		f.consents.Consent, d.Consent = d.Consent, f.consents
	})
	f.chatFixture = newChatFixtureGate(t, ctx, holder, choose...)
	f.physical.account = accountSnapshot()
	f.physical.verifyHook = func() {
		f.verifications++
		if f.verify != nil {
			f.verify()
		}
	}
	return f
}

func chatStartInput() wire.ChatStart {
	started := startModel()
	observed := accountSnapshot()
	return wire.ChatStart{
		SessionId:             "session",
		Prompt:                "Controlled ordinary first turn",
		Policy:                started.Policy,
		Profiles:              started.Profiles,
		Requested:             started.Requested,
		ConfirmedPrincipalKey: observed.PrincipalKey,
		Observation: wire.BrowserAccountObservation{
			State:            observed.State,
			Source:           observed.Source,
			PrincipalKey:     observed.PrincipalKey,
			ObservedAtMillis: envelope.Decimal(observed.ObservedAtMillis),
			ExpiresAtMillis:  envelope.Decimal(observed.ExpiresAtMillis),
		},
	}
}

func (f *chatStartFixture) effects() [4]int {
	return [4]int{f.physical.prepares, f.verifications, f.physical.sends, f.physical.observes}
}

func (f *chatStartFixture) startOrdinary(t *testing.T, operation string) wire.ChatStarted {
	t.Helper()
	out, err := f.start(context.Background(), operation, chatStartInput())
	if err != nil || out == nil || envelope.ValidateValue("ChatStarted", out) != nil {
		t.Fatal("compound ordinary start", out, err)
	}
	return *out
}

func (f *chatStartFixture) owned(t *testing.T, h wire.ChatHandle) held {
	t.Helper()
	actual, err := f.get(h.HandleId)
	if err != nil || actual.wire(t) != h {
		t.Fatal("exact retained owner", actual, err)
	}
	return actual
}

func (f *chatStartFixture) prepare(t *testing.T, h wire.ChatHandle) held {
	t.Helper()
	actual := f.owned(t, h)
	f.page(t, h.HandleId)
	return actual
}

func chatStartFollowInput(started wire.ChatStarted, previous wire.ChatHandle) wire.ChatCreate {
	return wire.ChatCreate{
		SessionId:      previous.Binding.SessionId,
		PreviousHandle: &previous.HandleId,
		Prompt:         "Controlled ordinary follow-up",
		Required:       started.Required,
		Selection:      started.Selection,
		Resolution:     started.Resolution,
	}
}

func (f *chatStartFixture) follow(t *testing.T, started wire.ChatStarted, operation string) wire.ChatHandle {
	t.Helper()
	h, err := f.create(context.Background(), operation, chatStartFollowInput(started, started.Handle))
	if err != nil || h == nil {
		t.Fatal("follow admitted through existing create", h, err)
	}
	return *h
}

func chatStartAssertNoComputer(t *testing.T, f *chatStartFixture) {
	t.Helper()
	for _, kind := range []string{"promote-conversation", "request-computer", "resolve-computer"} {
		if f.count(kind) != 0 {
			t.Fatal("ordinary startup used a Computer/read-intent transition", kind)
		}
	}
}

// contract is the message of a body of the wire.
func contract(body any, message proto.Message) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return protojson.Unmarshal(raw, message)
}

// asked runs one opened method and returns its own error, which the wire would
// only classify.
func (f *chatFixture) asked(ctx context.Context, method, operation string, body any) (proto.Message, error) {
	info := &connect.CallInfo{}
	if operation != "" {
		info.RequestHeader().Set("Operation-Id", operation)
	}
	return f.opened[method].Call(ctx, info, func(in proto.Message) error { return contract(body, in) })
}

func (f *chatFixture) start(ctx context.Context, operation string, in wire.ChatStart) (*wire.ChatStarted, error) {
	out, err := f.asked(ctx, "chat.conversation.start", operation, in)
	if err != nil {
		return nil, err
	}
	started, err := spelled[wire.ChatStarted](out)
	return &started, err
}

func (f *chatFixture) create(ctx context.Context, operation string, in wire.ChatCreate) (*wire.ChatHandle, error) {
	out, err := f.asked(ctx, "chat.conversation.create", operation, in)
	if err != nil {
		return nil, err
	}
	shown, err := spelled[wire.ChatHandle](out)
	return &shown, err
}

// call is one desktop call of a method, with the body as the wire spells it.
func (f *chatFixture) call(t *testing.T, method, operation string, body any) (*envelope.Outcome, error) {
	t.Helper()
	return f.callContext(context.Background(), t, method, operation, body)
}

func (f *chatFixture) callContext(ctx context.Context, t *testing.T, method, operation string, body any) (*envelope.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	route, exists := f.methods[method]
	if !exists || route.Handle == nil {
		t.Fatal("compound Chat wire route missing", method)
	}
	return route.Handle(ctx, envelope.Request{
		RequestID:   "chat-start-test",
		OperationID: operation,
		Body:        raw,
	})
}

// countdownContext stays live for a fixed number of Err observations and is
// cancelled afterwards, so a sweep visits every cancellation point in order.
type countdownContext struct {
	context.Context
	left int
}

func (c *countdownContext) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// spelled is an answer as the desktop reads it.
func spelled[Shown any](message proto.Message) (shown Shown, err error) {
	raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(message)
	if err != nil {
		return shown, err
	}
	return shown, json.Unmarshal(raw, &shown)
}

func shown[Shown any](t *testing.T, message proto.Message) Shown {
	t.Helper()
	out, err := spelled[Shown](message)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// picked is a selection of the wire as the domain holds it.
func picked(t *testing.T, w wire.BrowserSelection) selection.Selection {
	t.Helper()
	message := &chatv1.TurnSelection{}
	if err := contract(w, message); err != nil {
		t.Fatal(err)
	}
	return chosen(message)
}

func publishedResolution(t *testing.T, w wire.BrowserResolution) selection.ModelResolution {
	t.Helper()
	message := &chatv1.TurnResolution{}
	if err := contract(w, message); err != nil {
		t.Fatal(err)
	}
	return resolution(message)
}

// published is a turn that the contract admits beside the wire.
func published(t *testing.T, b conversationpeer.Binding) conversationpeer.Input {
	t.Helper()
	w := chatInput(false)
	return conversationpeer.Input{
		Binding: b,
		Required: conversationpeer.RequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		Selection:  conversationpeer.Selection(picked(t, w.Selection)),
		Resolution: beside(publishedResolution(t, w.Resolution)),
		Prompt:     w.Prompt,
	}
}

func beside(r selection.ModelResolution) conversationpeer.ModelResolution {
	return conversationpeer.ModelResolution{
		RequestedAlias:    r.RequestedAlias,
		RequestedExecutor: r.RequestedExecutor,
		RequestedEffort:   r.RequestedEffort,
		RequestedMode:     r.RequestedMode,
		Resolved:          conversationpeer.Selection(r.Resolved),
		ConfigSHA256:      r.ConfigSHA256,
		TranslationID:     r.TranslationID,
	}
}

func contracted(b turn.TurnBinding) conversationpeer.Binding {
	return conversationpeer.Binding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
		TaskID:            b.TaskID,
		TaskEpoch:         b.TaskEpoch,
		ParticipantID:     b.ParticipantID,
		TurnID:            b.TurnID,
		OperationID:       b.OperationID,
		TurnGeneration:    b.TurnGeneration,
	}
}

func finishTurn(t *testing.T, h held) *conversation.Result {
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
	if err := h.Acknowledge(ctx, r.ResultID); err != nil {
		t.Fatal("business result ACK", err)
	}
	if err := h.Observe(ctx, 10000); err != nil {
		t.Fatal("injected quiescence/settlement", err)
	}
	state, err := h.State(ctx)
	if err != nil {
		t.Fatal("settled first turn", err)
	}
	if !state.DeliveryAcknowledged || !state.LifecycleSettled || !state.Released || !state.FollowReady {
		t.Fatal("Follow before actual ACK/settlement/release", state)
	}
	return r
}

func assertRefusedSend(t *testing.T, f *chatFixture, h held, binding turn.TurnBinding, sends int) {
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
	// This explicit prohibited replay probe is answered locally, with no new
	// verification, journal write or Exchange Send. It is not a provider retry.
	err = h.Send(ctx)
	if err != nil || f.physical.sends != sends || f.physical.prepares != prepares || f.physical.observes != observes || len(f.records.entries) != entries {
		t.Fatal("known refusal admitted a replay", err)
	}
}

// state reads a turn over the wire.
func (f *chatFixture) state(t *testing.T, h wire.ChatHandle) wire.ChatState {
	t.Helper()
	out, err := f.call(t, "chat.conversation.state", "", wire.ChatHandleRequest{HandleId: h.HandleId})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ChatState", out.Data) != nil {
		t.Fatal(out, err)
	}
	var chatState wire.ChatState
	if err = json.Unmarshal(out.Data, &chatState); err != nil {
		t.Fatal(err)
	}
	if chatState.Handle != h {
		t.Fatal("state selected another handle", chatState)
	}
	return chatState
}

// wired is one prepared, tool-disabled turn driven over the wire.
func wired(t *testing.T) (*chatFixture, wire.ChatHandle) {
	t.Helper()
	f := newChatFixture(t)
	h, err := f.create(context.Background(), "wired", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	f.page(t, h.HandleId)
	return f, *h
}

func soon() string { return envelope.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli())) }

func send(t *testing.T, f *chatFixture, h wire.ChatHandle) {
	t.Helper()
	if sent, err := f.live.Send(context.Background(), h.HandleId); err != nil || !sent {
		t.Fatal(sent, err)
	}
}

func decoded[T any](t *testing.T, out *envelope.Outcome, err error) T {
	t.Helper()
	var v T
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	if err := json.Unmarshal(out.Data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func step(t *testing.T, f *chatFixture, operation string, h wire.ChatHandle) {
	t.Helper()
	out, err := f.call(t, "chat.conversation.observe", operation, wire.ChatAction{
		HandleId:       h.HandleId,
		DeadlineMillis: soon(),
	})
	decoded[wire.Empty](t, out, err)
}

func TestTheMethodsAndWhichRunBeside(t *testing.T) {
	var got []string
	for name, method := range newChatFixture(t).methods {
		if method.Handle == nil || method.AfterReply != nil {
			t.Fatal("unexpected method shape", name)
		}
		if method.Concurrent {
			name += " concurrent"
		}
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{"create", "events", "frame.ack", "observe concurrent", "result", "result.ack", "start", "state"}
	for i := range want {
		want[i] = "chat.conversation." + want[i]
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// bodies are admitted bodies of every method that names a turn.
func bodies() map[string]func(handle string) any {
	return map[string]func(handle string) any{
		"observe": func(id string) any {
			return wire.ChatAction{
				HandleId:       id,
				DeadlineMillis: soon(),
			}
		},
		"result.ack": func(id string) any {
			return wire.ChatResultAck{
				HandleId: id,
				ResultId: "result",
			}
		},
		"frame.ack": func(id string) any {
			return wire.ChatFrameAck{
				HandleId: id,
				Sequence: "1",
			}
		},
		"state":  func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"result": func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"events": func(id string) any {
			return wire.ChatEventsRequest{
				HandleId:      id,
				AfterSequence: "0",
			}
		},
	}
}

var reads = []string{"state", "result", "events"}

// Every effect method requires an operation identity and every read refuses one.
func TestEnvelopesAndUnknownHandlesAreRefused(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.create(context.Background(), "envelope", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	writes, prepares := len(f.records.entries), f.physical.prepares
	for method, body := range bodies() {
		right, wrong := "operation", ""
		if slices.Contains(reads, method) {
			right, wrong = "", "operation"
		}
		for name, c := range map[string]struct {
			operation string
			body      any
		}{
			"operation": {wrong, body(h.HandleId)},
			"handle":    {right, body("unowned")},
			"shape":     {right, map[string]string{"unexpected": "x"}},
		} {
			out, err := f.call(t, "chat.conversation."+method, c.operation, c.body)
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal(method, name, out, err)
			}
		}
	}
	for _, method := range []string{"start", "create"} {
		out, err := f.call(t, "chat.conversation."+method, "", map[string]string{})
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(method, out, err)
		}
	}
	if len(f.records.entries) != writes || f.physical.prepares != prepares || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("a refused envelope had effects")
	}
}

// A caller that left before the method began reaches no owner: a start says that
// nothing was admitted and every other call says nothing.
func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	f, h := wired(t)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	writes := len(f.records.entries)
	all := bodies()
	all["create"] = func(string) any { return chatInput(false) }
	for method, body := range all {
		operation := "left"
		if slices.Contains(reads, method) {
			operation = ""
		}
		out, err := f.callContext(ctx, t, "chat.conversation."+method, operation, body(h.HandleId))
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(method, out, err)
		}
	}
	out, err := f.callContext(ctx, t, "chat.conversation.start", "left", chatStartInput())
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_invalid" {
		t.Fatal(out, err)
	}
	if len(f.records.entries) != writes || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("a caller that left reached an owner")
	}
	// No call spent the operation it named.
	if _, err := f.create(context.Background(), "left", chatInput(false)); err != nil {
		t.Fatal("a caller that left spent the operation", err)
	}
}
