package task_test

// Controlled aggregate: real Chat lifecycle, browser adapter and result store;
// only journal persistence and the physical browser boundary are scripted.
// This is not native storage, DOM, installed-provider or delivery acceptance.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	chatrepoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	computerrepoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/memorygrants"
	"github.com/legrch/farol/tests/support/memoryresults"
	"github.com/legrch/farol/tests/support/taskfixture"
)

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{
	Device:   1,
	Inode:    3,
	OwnerUID: 501,
}

type chatComputerJournal struct {
	revision uint64
	entries  []chatrepoport.JournalEntry
	fail     string
	// hook runs once, inside the next commit.
	hook func()
}

func (j *chatComputerJournal) OpenJournal(_ context.Context, s journal.Scope) (*chatrepoport.JournalHead, error) {
	return &chatrepoport.JournalHead{
		Scope: s,
		Root:  chatRoot,
	}, nil
}

func (j *chatComputerJournal) CommitJournal(_ context.Context, w chatrepoport.JournalWrite) (*chatrepoport.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("controlled revision conflict")
	}
	j.revision = w.Revision
	j.entries = append(j.entries, w.Entry)
	if hook := j.hook; hook != nil {
		j.hook = nil
		hook()
	}
	if string(w.Entry.Kind) == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &chatrepoport.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*chatComputerJournal) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type chatComputerClock struct{}

func (chatComputerClock) NowMillis() uint64 { return 1 }

type chatComputerPhysical struct {
	account       approval.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	verifyHook    func()
	prompt        string // of the last Send
}

func (p *chatComputerPhysical) Exchange(_ context.Context, c browser.Command) (browser.Reply, error) {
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
		p.prompt = r.Prompt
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

type chatComputerFixture struct {
	ingress  *container.ChatIngress
	service  *lifecyclecap.Capability
	records  *chatComputerJournal
	physical *chatComputerPhysical
}

func newChatComputerFixture(t *testing.T) *chatComputerFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	scope := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
	physical := &chatComputerPhysical{}
	adapter, err := browserclient.New(ctx, browserclient.Scope{
		ProfileID:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, physical, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := memoryresults.New(ctx, chatRoot, scope, resultrepo.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	records := &chatComputerJournal{}
	service, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          records,
		Browser:          adapter,
		Results:          retained,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := container.NewChatIngress(service, wire.Context{
		ProfileId:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return &chatComputerFixture{
		ingress:  ingress,
		service:  service,
		records:  records,
		physical: physical,
	}
}

func chatComputerInput(tools bool) wire.ChatCreate {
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

// createTurn admits one turn of input, as chat.conversation.create does, and
// answers its handle as the desktop sees it.
func createTurn(ctx context.Context, chat *container.ChatIngress, operation string, input wire.ChatCreate) (*wire.ChatHandle, error) {
	command := turnsvc.CreateTurnCommand{
		OperationID: operation,
		SessionID:   input.SessionId,
		Previous:    input.PreviousHandle,
		Prompt:      input.Prompt,
	}
	// The members of the wire have the names of the fields of the command.
	for from, to := range map[any]any{
		&input.Required:   &command.Required,
		&input.Selection:  &command.Selection,
		&input.Resolution: &command.Resolution,
	} {
		raw, err := json.Marshal(from)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, to); err != nil {
			return nil, err
		}
	}
	out, err := chat.Service.CreateTurn(ctx, command)
	if err != nil {
		return nil, err
	}
	b := out.Binding
	return &wire.ChatHandle{
		HandleId: out.Handle,
		Binding: wire.ChatTurnBinding{
			ProfileId:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
			OwnerId:           b.OwnerID,
			SessionId:         b.SessionID,
			TaskId:            b.TaskID,
			TaskEpoch:         envelope.Decimal(b.TaskEpoch),
			ParticipantId:     b.ParticipantID,
			TurnId:            b.TurnID,
			OperationId:       b.OperationID,
			TurnGeneration:    envelope.Decimal(b.TurnGeneration),
		},
	}, nil
}

// heldTurn is a retained turn: its handle and the live turns it is one of.
type heldTurn struct {
	id    string
	turns *container.ChatIngress
}

func (h heldTurn) Send(ctx context.Context) error {
	_, err := h.turns.Live.Send(ctx, h.id)
	return err
}

func (h heldTurn) Observe(ctx context.Context, deadline uint64) error {
	return h.turns.Service.ObserveTurn(ctx, turnsvc.ObserveTurnCommand{
		Handle:         h.id,
		DeadlineMillis: deadline,
	})
}

func (h heldTurn) Events(ctx context.Context) ([]stream.Frame, error) {
	out, err := h.turns.Service.ReadEvents(ctx, turnsvc.ReadEventsQuery{Handle: h.id})
	if err != nil {
		return nil, err
	}
	return out.Frames, nil
}

func (h heldTurn) Result(ctx context.Context) (*conversation.Result, error) {
	out, err := h.turns.Service.ReadTurn(ctx, turnsvc.ReadTurnQuery{Handle: h.id})
	if err != nil {
		return nil, err
	}
	return &out.Result, nil
}

func (h heldTurn) State(ctx context.Context) (conversation.State, error) {
	out, err := h.turns.Service.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: h.id})
	if err != nil {
		return conversation.State{}, err
	}
	return out.State, nil
}

func (h heldTurn) Acknowledge(ctx context.Context, resultID string) error {
	return h.turns.Service.AcknowledgeTurn(ctx, turnsvc.AcknowledgeTurnCommand{
		Handle:   h.id,
		ResultID: resultID,
	})
}

// prepare gives the oldest queued turn its page, which is the given one's: a Send
// of a turn nobody holds asks for the page and sends nothing.
func (f *chatComputerFixture) prepare(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	other, err := envelope.NewID()
	if err != nil {
		t.Fatal(err)
	}
	written := len(f.records.entries)
	sent, err := f.ingress.Live.Send(ctx, other)
	if err != nil || sent {
		t.Fatal("prepare", sent, err)
	}
	state, err := (heldTurn{id, f.ingress}).State(ctx)
	if err != nil {
		t.Fatal("prepare", err)
	}
	for _, entry := range f.records.entries[written:] {
		if entry.Kind == "prepared" && entry.Binding == state.Binding {
			return
		}
	}
	t.Fatal("prepare: the page went elsewhere", f.records.entries[written:])
}

func (f *chatComputerFixture) start(t *testing.T, operation string, input wire.ChatCreate) heldTurn {
	t.Helper()
	ctx := context.Background()
	h, err := createTurn(ctx, f.ingress, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	f.prepare(t, h.HandleId)
	actual := heldTurn{h.HandleId, f.ingress}
	if err = actual.Send(ctx); err != nil {
		t.Fatal("send", err)
	}
	for n := 0; n < 2; n++ {
		if err = actual.Observe(ctx, 10000); err != nil {
			t.Fatal("observe before tool", err)
		}
	}
	frames, err := actual.Events(ctx)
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

// end observes the started turn to its whole reply, after which it is nobody's
// parent. It takes no test: a provider's hook calls it on another goroutine.
func (f *chatComputerFixture) end(h heldTurn) error {
	for range 2 {
		if err := h.Observe(context.Background(), 10000); err != nil {
			return err
		}
	}
	return nil
}

func (f *chatComputerFixture) finish(t *testing.T, h heldTurn) *conversation.Result {
	t.Helper()
	ctx := context.Background()
	if err := f.end(h); err != nil {
		t.Fatal("observe after tool", err)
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

// Only native publication/Store persistence is doubled. Derive/Create, the
// actual repository snapshot, execution lease and workspace service all run.
type chatComputerStore struct {
	*memorygrants.Grants
	approval   authority.Approval
	clock      *computerClockFixture
	revision   uint64
	admits     int
	afterAdmit func()
	fault      string
	entries    []authority.Admission
	// onStatus runs once, inside the next approval status read.
	onStatus func()
}

// RevokeParticipant revokes in the grants, whatever the revision.
func (s *chatComputerStore) RevokeParticipant(_ context.Context, id string) error {
	s.Grants.RevokeParticipant(id)
	return nil
}

func (*chatComputerStore) WithdrawOriginalStopParticipant(context.Context, computerrepoport.WithdrawOriginalStopParticipantParams) error {
	return errors.New("unexpected original stop")
}

// StopStatus models a fresh store with no outstanding original Stop custody.
func (s *chatComputerStore) StopStatus(context.Context) (accessrepo.StopState, error) {
	return accessrepo.StopState{}, nil
}

// StopRestricted is the connector Close view of the same fresh Stop custody.
func (s *chatComputerStore) StopRestricted(ctx context.Context) (bool, error) {
	state, err := s.StopStatus(ctx)
	return state.Restricted, err
}

func (s *chatComputerStore) Status(context.Context) (accessrepo.Status, error) {
	if hook := s.onStatus; hook != nil {
		s.onStatus = nil
		hook()
	}
	if s.fault == "status-after" && s.admits > 0 {
		return accessrepo.Status{}, errors.New("controlled status unavailable")
	}
	return accessrepo.Status{
		Revision:        s.revision,
		Generation:      s.approval.Generation,
		ApprovalPresent: true,
	}, nil
}

func (*chatComputerStore) UpdateApproval(context.Context, computerrepoport.ApprovalParams) error {
	return errors.New("unexpected publication")
}

func (s *chatComputerStore) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	return inspect(accessrepo.Status{
		Revision:        s.revision,
		Generation:      a.Generation,
		ApprovalPresent: true,
	}, &a)
}

func (*chatComputerStore) UpdateApprovalWithPublication(context.Context, computerrepoport.UpdateApprovalWithPublicationParams) error {
	return errors.New("unexpected renewal")
}

func (s *chatComputerStore) Admit(ctx context.Context, p computerrepoport.AdmitParticipantParams) (*authority.Participant, error) {
	s.admits++
	if ctx.Err() != nil || p.Revision != s.revision {
		return nil, errors.New("controlled stale revision")
	}
	if s.fault == "refused" {
		return nil, authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	}
	grant, err := authority.Derive(s.approval, p.Admission, s.clock.Now())
	if err != nil {
		return nil, err
	}
	participant, err := authority.Create(*grant, p.Participant)
	if err != nil {
		return nil, err
	}
	s.entries = append(s.entries, p.Admission)
	s.PutParticipant(*participant)
	s.revision++
	if s.afterAdmit != nil {
		s.afterAdmit()
	}
	switch s.fault {
	case "unknown":
		return nil, &accessrepo.CommitFailure{Unknown: true}
	case "nil":
		return nil, nil
	case "crossed":
		out := participant.Clone()
		out.ParticipantID = "foreign"
		return &out, nil
	case "unchanged-revision":
		s.revision--
	}
	return participant, nil
}

func (f *chatComputerFixture) computer(t *testing.T) (*ComputerIngress, *chatComputerStore, *computerWorkspaceFixture, *computerClockFixture) {
	t.Helper()
	ingress, store, native, clock := f.unpublished(t)
	ingress.publish(wire.ComputerAuthorityPublication{
		StoreRevision:      "1",
		SettingsRevision:   "1",
		PublishOperationId: "publication",
	}, store.approval, false)
	return ingress, store, native, clock
}

// unpublished is computer before its first publication, its fence withdrawn
// once.
func (f *chatComputerFixture) unpublished(t *testing.T) (*ComputerIngress, *chatComputerStore, *computerWorkspaceFixture, *computerClockFixture) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	approved := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/disposable",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    clock.Now().Add(time.Hour),
	}
	store := &chatComputerStore{
		Grants:   memorygrants.New(),
		approval: approved,
		clock:    clock,
		revision: 1,
	}
	store.PutApproval(approved)
	native := &computerWorkspaceFixture{}
	ingress := withClaims(&ComputerIngress{
		store:  store,
		native: native,
		clock:  clock,
		peer: wire.Context{
			ProfileId:         "profile",
			BackendGeneration: "backend",
		},
		ownerID:    "owner",
		computerID: "computer",
	})
	ingress.attachChat(t, f.service)
	if _, err := ingress.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return ingress, store, native, clock
}

func (f *chatComputerFixture) count(kind string) int {
	n := 0
	for _, e := range f.records.entries {
		if string(e.Kind) == kind {
			n++
		}
	}
	return n
}

// chatComputerWireConnect shares Chat with the read intents and serves both.
func chatComputerWireConnect(t *testing.T, f *chatComputerFixture, computer *ComputerIngress) *taskfixture.TaskWireTestPeer {
	t.Helper()
	if err := shareChat(f.ingress, computer); err != nil {
		t.Fatal(err)
	}
	return chatComputerWireServe(t, f, computer)
}

func chatComputerWireServe(t *testing.T, f *chatComputerFixture, computer *ComputerIngress) *taskfixture.TaskWireTestPeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	browserExchange, err := container.BrowserExchange(ctx, f.ingress.Peer())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	polled, err := invocation.Open(container.BrowserCalls(browserExchange))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	methods, err := envelope.Merge(computer.Methods(), polled, chatMethods(t, f.ingress))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    "chat-computer",
		ProfileID:  "profile",
		Generation: "backend",
		Methods:    methods,
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("CPU chat/computer server did not close")
		}
	})
	p := &taskfixture.TaskWireTestPeer{
		T:     t,
		In:    send,
		Out:   receive,
		Scope: f.ingress.Peer(),
	}
	r := p.Call("core.handshake", "", `{"protocolMajor":2,"protocolMinor":0,"buildId":"chat-computer","profileId":"profile"}`)
	if r.Result == nil || r.Result.Status != "ok" {
		t.Fatal(r)
	}
	return p
}

func chatComputerWireJSON(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

// A publication replaced before the admission reaches its owner refuses that
// admission, which changed nothing: the admission under the publication that
// replaced it succeeds.
func TestChatComputerAdmissionUnderAReplacedPublicationIsRefused(t *testing.T) {
	p := newTaskPublicationFixture(t)
	replaced := p.publish(t, nil)
	current := p.publish(t, nil)
	if err := shareChat(p.f.chat.ingress, p.ingress); err != nil {
		t.Fatal(err)
	}
	admit := func(operation string, receipt wire.ComputerAuthorityPublication) (*intent.Receipt, error) {
		return p.ingress.Admit(context.Background(), operation, readIntentAdmission{
			Publication:  receipt,
			SessionId:    "session",
			TaskId:       "task",
			TurnId:       "turn",
			WorkspaceIds: []string{p.metadata.WorkspaceID},
		})
	}
	out, err := admit("admit-replaced", *replaced)
	var refused *failure.Error
	if out != nil || !errors.As(err, &refused) || refused.Code() != "COMPUTER_ADMISSION_REFUSED" || operationClaimed(p.ingress, "admit-replaced") || p.store.admits != 0 {
		t.Fatal("admission under the replaced publication", out, err)
	}
	// The refused admission consumed neither its Task nor its Turn.
	admitted, err := admit("admit-current", *current)
	if err != nil || admitted.TaskID != "task" || admitted.TurnID != "turn" || p.store.admits != 1 {
		t.Fatal("admission under the current publication", admitted, err)
	}
}

// chatMethods are the calls of one conversation owner and of its sender, opened as
// boot does.
func chatMethods(t *testing.T, ingress *container.ChatIngress) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(container.TurnCalls(ingress.Service))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

func TestChatIngressMethodSetAndConcurrency(t *testing.T) {
	f := newChatComputerFixture(t)
	var got []string
	for name, method := range chatMethods(t, f.ingress) {
		if method.Handle == nil || method.AfterReply != nil {
			t.Fatal("method shape changed", name)
		}
		got = append(got, fmt.Sprintf("%s %t", name, method.Concurrent))
	}
	slices.Sort(got)
	want := []string{
		"chat.conversation.create false", "chat.conversation.events false",
		"chat.conversation.frame.ack false", "chat.conversation.observe true", "chat.conversation.result false",
		"chat.conversation.result.ack false", "chat.conversation.start false",
		"chat.conversation.state false",
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestCompositionRefusesAnUninitializedChatIngress(t *testing.T) {
	f := newChatComputerFixture(t)
	empty := &container.ChatIngress{}
	computer, _, _, _ := f.computer(t)
	if err := shareChat(empty, computer); err == nil {
		t.Fatal("empty Chat ingress accepted")
	}
	// Chat is shared once: the refused composition left the place free.
	if err := shareChat(f.ingress, computer); err != nil {
		t.Fatal("a refused composition shared its Chat host", err)
	}
	if parentpeer.Bound(f.ingress.Peer(), f.ingress.Owner(), empty, envelope.ValidateValue, envelope.ValidID) {
		t.Fatal("empty Chat ingress named the profile identity")
	}
}

// The read intents of a root take only the Chat host of that root and owner, and
// refuse anything else with the one unavailable refusal.
func TestCompositionRefusesAForeignChatHost(t *testing.T) {
	f := newChatComputerFixture(t)
	for name, edit := range map[string]func(*ComputerIngress){
		"peer":  func(s *ComputerIngress) { s.peer.BackendGeneration = "other" },
		"owner": func(s *ComputerIngress) { s.ownerID = "other" },
	} {
		computer, _, _, _ := f.computer(t)
		peer, owner := computer.peer, computer.ownerID
		edit(computer)
		if err := shareChat(f.ingress, computer); !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Fatal(name, err)
		}
		computer.peer, computer.ownerID = peer, owner
		if err := shareChat(f.ingress, computer); err != nil {
			t.Fatal(name, "a refused composition shared its Chat host", err)
		}
	}
}
