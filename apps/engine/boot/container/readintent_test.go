package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/browser"
	turndesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// readOnlyPeer is the desktop's side of one read-only ChatGPT task over the real
// owners: the prepared task in a state directory, Computer's intent and read
// route, Chat's turns and the pipe.
type readOnlyPeer struct {
	*taskWireTestPeer
	ingress *ComputerIngress
	f       *chatComputerFixture
	store   *chatComputerStore
	files   *computerWorkspaceFixture
	facts   wire.ChatTaskFacts
	at      wire.ComputerAuthorityPublication
}

const readOnlyTaskID = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

func newReadOnlyPeer(t *testing.T) *readOnlyPeer {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, store, native, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	computer.setAccountClock(&accountSendClock{now: 1})
	f.physical.account = accountSendSnapshot()
	directory := t.TempDir()
	state := func(open func(string) error) error { return open(directory) }
	r := owners{conversations: f.ingress, ingress: computer}
	if err := r.openOperations(state, "test"); err != nil {
		t.Fatal(err)
	}
	return &readOnlyPeer{taskWireTestPeer: chatComputerWireConnectOwned(t, f, computer, &r), ingress: computer, f: f, store: store, files: native, at: computer.receipt(), facts: readOnlyFacts()}
}

// readOnlyFacts is the desktop's saying of a verified setup over "work".
func readOnlyFacts() wire.ChatTaskFacts {
	account, build, work, generation := strings.Repeat("c", 64), "test", "work", "3"
	return wire.ChatTaskFacts{BuildId: "test", Settings: &wire.ChatTaskSettings{Account: &account, AccountBuildId: &build, ComputerGeneration: "3",
		VerifiedWorkspaceId: &work, VerifiedGeneration: &generation, Workspaces: []wire.ChatTaskWorkspace{{WorkspaceId: "work", Identified: true}}}}
}

func (p *readOnlyPeer) prepare() wire.ChatReadonlyPrepared {
	return taskWireTestData[wire.ChatReadonlyPrepared](p.t, p.call("chat.readonly.prepare", "readonly-prepare", chatComputerWireJSON(p.t, wire.ChatReadonlyPrepare{
		OperationId: readOnlyTaskID, SessionId: "session", TurnId: "readonly-turn", WorkspaceId: "work", WorkspaceLabel: "Work", RelativePath: "note.md", Publication: p.at, Facts: p.facts,
	})), "ChatReadonlyPrepared")
}

func (p *readOnlyPeer) approve() {
	in := readAccountInput(computerpeer.IntentReceipt{})
	taskWireTestData[wire.Empty](p.t, p.call("chat.readonly.approve", "readonly-approve", chatComputerWireJSON(p.t, wire.ChatReadonlyApprove{
		OperationId: readOnlyTaskID, ConfirmedPrincipalKey: in.ConfirmedPrincipalKey, Observation: in.Observation})), "Empty")
}

func (p *readOnlyPeer) asked(operation string) wire.Response {
	in := readSelectionInput(computerpeer.IntentReceipt{})
	return p.call("chat.readonly.submit", operation, chatComputerWireJSON(p.t, wire.ChatReadonlySubmit{
		OperationId: readOnlyTaskID, Facts: p.facts, Saved: true, Confirmed: true, Policy: in.Policy, Profiles: in.Profiles, Requested: in.Requested}))
}

func (p *readOnlyPeer) submit(operation string) wire.ChatReadonlySubmitted {
	return taskWireTestData[wire.ChatReadonlySubmitted](p.t, p.asked(operation), "ChatReadonlySubmitted")
}

func TestAReadOnlyTaskIsSentOnceOverTheRealOwners(t *testing.T) {
	p := newReadOnlyPeer(t)
	if got := p.prepare(); got.Bytes != "4" || got.ContextCharacters != 4 || p.files.calls != 1 || p.f.physical.prepares != 0 {
		t.Fatal(got, p.files.calls)
	}
	if got := p.submit("without-account"); got.Code == nil || *got.Code != "CHATGPT_ACCOUNT_CONFIRMATION_INVALID" || got.Started != nil || got.Dropped {
		t.Fatal(got)
	}
	p.approve()
	got := p.submit("send")
	if got.Code != nil || !got.Sent || got.Started == nil || got.Started.Handle.Binding.TaskId != readOnlyTaskID || got.Started.Selection.ModelId != "controlled-model" {
		t.Fatal(got)
	}
	if p.f.physical.sends != 1 || p.f.count("promote-conversation") != 1 || p.f.count("dispatch") != 1 {
		t.Fatal(p.f.physical.sends, p.f.count("dispatch"))
	}
	// The turn is the admission's own, and its message has the text Go read.
	wanted, err := rules.Compose("Work", "note.md", "test")
	if err != nil || got.Started.Handle.Binding.OperationId != "readonly-prepare" || p.f.physical.prompt != wanted.Text {
		t.Fatal(got.Started.Handle.Binding.OperationId, p.f.physical.prompt, err)
	}
	// Neither the task nor its turn is sent again.
	if again := p.asked("send-again"); again.Result == nil || again.Result.Status != "unknown" || again.Result.Code == nil || *again.Result.Code != "CHATGPT_CONVERSATION_UNCONFIRMED" {
		t.Fatal(again)
	}
	dispatched := taskWireTestData[wire.ChatDispatched](t, p.call("chat.conversation.dispatch", "again", chatComputerWireJSON(t, wire.ChatDispatch{HandleId: got.Started.Handle.HandleId})), "ChatDispatched")
	if !dispatched.Sent || p.f.physical.sends != 1 {
		t.Fatal(dispatched, p.f.physical.sends)
	}
	discard := p.call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID}))
	if discard.Result == nil || discard.Result.Status != "refused" || discard.Result.Code == nil || *discard.Result.Code != "CHATGPT_CONVERSATION_REFUSED" {
		t.Fatal(discard)
	}
}

func TestADiscardedReadOnlyTaskLeavesNoIntent(t *testing.T) {
	p := newReadOnlyPeer(t)
	p.prepare()
	taskWireTestData[wire.Empty](t, p.call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID})), "Empty")
	if p.f.count("cancel") != 1 || p.f.count("acknowledge") != 1 {
		t.Fatal("the intent was not withdrawn")
	}
	if got := p.submit("late"); got.Code == nil || *got.Code != "CHATGPT_TASK_PREVIEW_NOT_FOUND" || p.f.physical.prepares != 0 {
		t.Fatal(got)
	}
	// A late Send of a discarded preview leaves the root usable.
	if err := p.ingress.claim("unrelated-operation"); err != nil || p.f.physical.sends != 0 {
		t.Fatal("the root was closed", err)
	}
}

// An unsupported model is a known refusal of the Send, which queues nothing and
// keeps the preview.
func TestAReadOnlyTaskOfAnUnsupportedModelIsNotSent(t *testing.T) {
	p := newReadOnlyPeer(t)
	p.prepare()
	p.approve()
	in := readSelectionInput(computerpeer.IntentReceipt{})
	in.Profiles[0].RuntimeModel = "unsupported"
	writes := len(p.f.journal.entries)
	got := taskWireTestData[wire.ChatReadonlySubmitted](t, p.call("chat.readonly.submit", "unsupported", chatComputerWireJSON(t, wire.ChatReadonlySubmit{
		OperationId: readOnlyTaskID, Facts: p.facts, Saved: true, Confirmed: true, Policy: in.Policy, Profiles: in.Profiles, Requested: in.Requested})), "ChatReadonlySubmitted")
	if got.Code == nil || *got.Code != "CHATGPT_CONVERSATION_REFUSED" || got.Started != nil || got.Dropped || len(p.f.journal.entries) != writes || p.f.physical.sends != 0 {
		t.Fatal(got)
	}
	if again := p.submit("supported"); again.Code != nil || !again.Sent || p.f.physical.sends != 1 {
		t.Fatal(again)
	}
}

// The promotion inside chat.readonly.submit waits for Chat's writer, which here
// only a browser reply on the same pipe releases. submit leaves the pipe reader,
// so the reply is read, both requests finish and nothing is poisoned.
func TestReadIntentPromotionLetsTheBrowserReplyThatFreesChatBeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	peer := wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}
	exchange, err := browserdesktop.New(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	// The composed Chat owner, over the exchange that the pipe serves.
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, exchange, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatComputerJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := NewChatIngress(service, peer, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f := &chatComputerFixture{ingress: ingress, service: service, journal: journal, physical: &chatComputerPhysical{}}
	computer, _, _, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	computer.setAccountClock(&accountSendClock{now: 1})
	// The composed runtime shares Chat before the first admission.
	if err := ShareChat(f.ingress, computer.held, computer.intents); err != nil {
		t.Fatal(err)
	}
	served := owners{conversations: f.ingress, ingress: computer, browser: exchange}
	directory := t.TempDir()
	if err := served.openOperations(func(open func(string) error) error { return open(directory) }, "test"); err != nil {
		t.Fatal(err)
	}
	methods, err := (&nativeRuntime{owners: served}).Methods()
	if err != nil {
		t.Fatal(err)
	}
	p := taskWireTestConnectMethods(t, methods, peer)
	replies := make(chan wire.Response, 8)
	go func() {
		defer close(replies)
		for {
			raw, err := ipc.ReadFrame(p.out)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			replies <- response
		}
	}()
	send := func(method, operation string, body any) string {
		id, at := p.nextID(), peer
		raw, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &at, OperationId: taskWireOptional(operation), Body: []byte(chatComputerWireJSON(t, body))}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ipc.WriteFrame(p.in, raw); err != nil {
			t.Fatal("write", err)
		}
		return id
	}
	early := map[string]wire.Response{}
	// first is the one of ids that was replied to first.
	first := func(ids ...string) string {
		for {
			for _, id := range ids {
				if _, found := early[id]; found {
					return id
				}
			}
			select {
			case r, open := <-replies:
				if !open || r.Id == nil {
					t.Fatal("pipe ended")
				}
				early[*r.Id] = r
			case <-time.After(4 * time.Second):
				t.Fatal("no reply", ids)
			}
		}
	}
	await := func(id string) wire.Outcome {
		r := early[first(id)]
		if r.Result == nil || r.Result.Status != "ok" {
			t.Fatalf("request failed: %+v %+v", r.Result, r.Error)
		}
		return *r.Result
	}
	await(send("chat.readonly.prepare", "readonly-prepare", wire.ChatReadonlyPrepare{
		OperationId: readOnlyTaskID, SessionId: "session", TurnId: "readonly-turn", WorkspaceId: "work", WorkspaceLabel: "Work", RelativePath: "note.md", Publication: computer.receipt(), Facts: readOnlyFacts()}))
	account := readAccountInput(computerpeer.IntentReceipt{})
	await(send("chat.readonly.approve", "readonly-approve", wire.ChatReadonlyApprove{OperationId: readOnlyTaskID, ConfirmedPrincipalKey: account.ConfirmedPrincipalKey, Observation: account.Observation}))
	earlier, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(ctx, "earlier", chatComputerInput(false))
	if err != nil {
		t.Fatal(err)
	}
	soon := func() string {
		return envelope.Decimal(uint64(time.Now().Add(4 * time.Second).UnixMilli()))
	}
	// next asks for a command for the page, command is the one it got, and answer
	// replies to it as a page that does what it is asked.
	next := func() string { return send("chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon()}) }
	command := func(asked string) *wire.BrowserCommand {
		var got wire.BrowserNextResult
		if err := json.Unmarshal(await(asked).Data, &got); err != nil || got.Command == nil {
			t.Fatal("no browser command", err)
		}
		return got.Command
	}
	decode := func(c *wire.BrowserCommand, into any) {
		if err := json.Unmarshal(c.Body, into); err != nil {
			t.Fatal(err)
		}
	}
	fact := func(value string) wire.BrowserControlFact {
		return wire.BrowserControlFact{Source: "public-control", Value: value, Literal: value}
	}
	var sends []string
	answer := func(c *wire.BrowserCommand) string {
		var answered any
		switch c.Kind {
		case "prepare":
			var asked wire.BrowserPrepare
			decode(c, &asked)
			answered = wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease, ViewId: "view-" + asked.Lease.Identity.OperationId, ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}}
		case "verify-send":
			var check wire.BrowserVerifySend
			decode(c, &check)
			answered = wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: check.Binding, Pinned: check.Requested, Required: check.Required,
				Observed:           wire.BrowserSelectionFacts{Model: fact(check.Requested.ModelId), Effort: fact(check.Requested.Effort), Mode: fact(check.Requested.Mode), Connector: wire.BrowserControlFact{Source: "unknown"}, ObservedAtMillis: "1"},
				PreviousUserTurnId: check.PreviousUserTurnId, PreviousReplyId: check.PreviousReplyId, IntentDigest: check.IntentDigest, EvidenceId: "proof-" + check.Binding.Lease.Identity.OperationId}}
			// The read-only turn is sent only for the account that was approved.
			if seen := readAccountInput(computerpeer.IntentReceipt{}).Observation; check.Requested.AccountId == seen.PrincipalKey {
				verified := answered.(wire.BrowserVerified)
				verified.Verification.Account = &seen
				answered = verified
			}
		case "send":
			var physical wire.BrowserSend
			decode(c, &physical)
			sends = append(sends, physical.Binding.Lease.Identity.OperationId)
			answered = wire.BrowserSent{Binding: physical.Binding, VerificationId: physical.Verification.EvidenceId, Status: "submitted"}
		default:
			t.Fatal("unasked browser command", c.Kind)
		}
		body, err := json.Marshal(answered)
		if err != nil {
			t.Fatal(err)
		}
		return send("chat.browser.reply", c.CommandId, wire.BrowserReply{CommandId: c.CommandId, Kind: c.Kind, Body: body})
	}
	dispatch := send("chat.conversation.dispatch", "dispatch", wire.ChatDispatch{HandleId: earlier.HandleId})
	held := command(next())
	if held.Kind != "prepare" {
		t.Fatal("first command", held.Kind)
	}
	// The preparation now holds Chat's writer until the browser answers.
	model := readSelectionInput(computerpeer.IntentReceipt{})
	promotion := send("chat.readonly.submit", "submit", wire.ChatReadonlySubmit{OperationId: readOnlyTaskID, Facts: readOnlyFacts(), Saved: true, Confirmed: true, Policy: model.Policy, Profiles: model.Profiles, Requested: model.Requested})
	await(answer(held))
	for len(sends) < 1 {
		await(answer(command(next())))
	}
	var submitted wire.ChatReadonlySubmitted
	var dispatched wire.ChatDispatched
	asked := next()
	if first(promotion, asked) == promotion {
		// The page takes one step at a time. A turn that came during the earlier
		// one's stays queued, and the window asks for it again.
		if err := json.Unmarshal(await(promotion).Data, &submitted); err != nil || submitted.Started == nil || submitted.Sent {
			t.Fatal(submitted, err)
		}
		await(dispatch)
		promotion = send("chat.conversation.dispatch", "dispatch-queued", wire.ChatDispatch{HandleId: submitted.Started.Handle.HandleId})
	}
	for await(answer(command(asked))); len(sends) < 2; {
		await(answer(command(next())))
	}
	if err := json.Unmarshal(await(promotion).Data, &submitted); err != nil || submitted.Started == nil || !submitted.Sent {
		t.Fatal(submitted, err)
	}
	if err := json.Unmarshal(await(dispatch).Data, &dispatched); err != nil || !dispatched.Sent || !slices.Equal(sends, []string{earlier.Binding.OperationId, "readonly-prepare"}) {
		t.Fatal("the earlier turn went first", dispatched, sends, err)
	}
	if computer.rootState().Unknown() || f.count("prepared") != 2 || f.count("promote-conversation") != 1 || f.count("dispatch") != 2 {
		t.Fatal("poisoned or unqueued", f.count("prepared"), f.count("promote-conversation"))
	}
}

// The requests these tests make of the read intents' owner. Production reaches
// the same owner in process, through chat.readonly.*.
type (
	readIntentAdmission struct {
		Publication               wire.ComputerAuthorityPublication
		SessionId, TaskId, TurnId string
		WorkspaceIds              []string
	}
	readAccountConfirmation struct {
		Admission             computerpeer.IntentReceipt
		Observation           wire.BrowserAccountObservation
		ConfirmedPrincipalKey string
	}
	readApproved struct {
		Admission                computerpeer.IntentReceipt
		ApprovalId, PrincipalKey string
	}
	readSelection struct {
		Admission computerpeer.IntentReceipt
		Policy    wire.ChatModelPolicy
		Requested wire.ChatModelRequest
		Profiles  []wire.ChatBrowserModelProfile
	}
	readResolved struct {
		Admission  computerpeer.IntentReceipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
	}
	readPromotion struct {
		Admission  computerpeer.IntentReceipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
		Prompt     string
	}
	readWithdrawal struct{ Admission computerpeer.IntentReceipt }
	readWithdrawn  struct{ Admission computerpeer.IntentReceipt }
)

func (s *ComputerIngress) Admit(ctx context.Context, operation string, in readIntentAdmission) (*computerpeer.IntentReceipt, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	out, err := s.intents.Admit(ctx, intentsvc.AdmitCommand{OperationID: operation, Publication: connectordesktop.PublicationFromWire(in.Publication),
		SessionID: in.SessionId, TaskID: in.TaskId, TurnID: in.TurnId, WorkspaceIDs: in.WorkspaceIds, Digest: hex.EncodeToString(digest[:])})
	if err != nil {
		return nil, err
	}
	return &out.Receipt, nil
}

func portReadSelection(s wire.BrowserSelection) computerpeer.IntentSelection {
	return computerpeer.IntentSelection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountId, ModelID: s.ModelId, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorId, ConnectorGrantID: s.ConnectorGrantId}
}

func (s *ComputerIngress) promoteRead(ctx context.Context, operation string, in readPromotion) (*wire.ChatHandle, error) {
	r := in.Resolution
	out, err := s.intents.Promote(ctx, intentsvc.PromoteCommand{OperationID: operation, Receipt: in.Admission,
		Promotion: computerpeer.IntentPromotion{Prompt: in.Prompt, Selection: portReadSelection(in.Selection),
			Resolution: computerpeer.IntentResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: portReadSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationId},
			Required:   computerpeer.IntentControls{Model: in.Required.Model, Effort: in.Required.Effort, Mode: in.Required.Mode, Connector: in.Required.Connector}}})
	if err != nil {
		return nil, err
	}
	b := out.Handle.Binding
	return &wire.ChatHandle{HandleId: out.Handle.ID, Binding: wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: envelope.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: envelope.Decimal(b.TurnGeneration)}}, nil
}

func (s *ComputerIngress) withdrawRead(ctx context.Context, operation string, in readWithdrawal) (*readWithdrawn, error) {
	if _, err := s.intents.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: operation, Receipt: in.Admission}); err != nil {
		return nil, err
	}
	return &readWithdrawn{Admission: in.Admission}, nil
}

func (s *ComputerIngress) reads() intentsvc.Fixture { return intentsvc.FixtureOf(s.intents) }

func (s *ComputerIngress) setAccountClock(clock computerpeer.IntentClock) {
	s.reads().SetApprovals(clock)
}

func (s *ComputerIngress) attachChat(t *testing.T, chat *chatlifecycle.Service) {
	t.Helper()
	if _, err := s.intents.Attach(context.Background(), intentsvc.AttachCommand{Chat: IntentChat(conversation.New(chat), nil)}); err != nil {
		t.Fatal(err)
	}
}

// consumed counts the Task and Turn IDs the root has admitted.
func (s *ComputerIngress) consumed() int {
	tasks, turns := s.reads().Consumed()
	return len(tasks) + len(turns)
}
