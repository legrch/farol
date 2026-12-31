package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	mutation "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/mapping"
)

// Only native publication/Store persistence is doubled. Derive/Create, the
// actual repository snapshot, execution lease and workspace service all run.
type chatComputerStore struct {
	*accessrepo.Repository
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
	return accessrepo.Status{Revision: s.revision, Generation: s.approval.Generation, ApprovalPresent: true}, nil
}

func (*chatComputerStore) UpdateApproval(context.Context, uint64, authority.Approval) error {
	return errors.New("unexpected publication")
}

func (s *chatComputerStore) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	return inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
}

func (*chatComputerStore) UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error {
	return errors.New("unexpected renewal")
}

func (*chatComputerStore) TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (accessrepo.Status, error) {
	return accessrepo.Status{}, errors.New("unexpected transition")
}

func (s *chatComputerStore) Admit(ctx context.Context, revision uint64, in authority.Admission, who authority.ParticipantAdmission) (*authority.Participant, error) {
	s.admits++
	if ctx.Err() != nil || revision != s.revision {
		return nil, errors.New("controlled stale revision")
	}
	if s.fault == "refused" {
		return nil, authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	}
	grant, err := authority.Derive(s.approval, in, s.clock.Now())
	if err != nil {
		return nil, err
	}
	participant, err := authority.Create(*grant, who)
	if err != nil {
		return nil, err
	}
	s.entries = append(s.entries, in)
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

// computerMutationDependencies is the write owners a test composes over.
type computerMutationDependencies = computercapability.MutationOwners

// unservedJournal holds what a journal double does not serve, one level below
// what it does.
type unservedJournal struct{ computerrepo.MutationJournal }

// emptyProcessJournal is a working journal that holds no process: it reserves
// and publishes none, and has none to read.
type emptyProcessJournal struct{}

func (emptyProcessJournal) ConnectorProcessReservation(processdomain.ConnectorScope) (computerrepo.ProcessReservation, error) {
	return nil, errors.New("no reservation")
}

func (emptyProcessJournal) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (emptyProcessJournal) LoadProcessTerminal(context.Context, mutation.Identity) (*processdomain.Completion, error) {
	return nil, nil
}

func (emptyProcessJournal) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type chatMutationJournal struct {
	unservedJournal
	emptyProcessJournal
	records               map[mutation.Identity]mutation.State
	admits, saves, loads  int
	admitFault, saveFault string
	beforeAdmit           func()
	afterLoad             func()
}

func (j *chatMutationJournal) Admit(_ context.Context, input *mutation.State) (computerrepo.MutationAdmission, error) {
	j.admits++
	if j.beforeAdmit != nil {
		j.beforeAdmit()
	}
	if j.admitFault == "before" {
		return computerrepo.MutationAdmission{}, errors.New("controlled uncertain admit")
	}
	key := input.Binding().Identity
	if old, ok := j.records[key]; ok {
		copy := old.Clone()
		return computerrepo.MutationAdmission{Status: computerrepo.MutationExisting, Record: &copy}, nil
	}
	j.records[key] = input.Clone()
	if j.admitFault == "after" {
		return computerrepo.MutationAdmission{}, errors.New("controlled lost admit ACK")
	}
	copy := input.Clone()
	status := computerrepo.MutationAdmitted
	if j.admitFault == "existing" {
		status = computerrepo.MutationExisting
	}
	return computerrepo.MutationAdmission{Status: status, Record: &copy}, nil
}

func (j *chatMutationJournal) Save(_ context.Context, input *mutation.State) error {
	j.saves++
	if j.saveFault == "before" {
		return errors.New("controlled uncertain Save")
	}
	key := input.Binding().Identity
	old, ok := j.records[key]
	if !ok {
		return errors.New("missing controlled intent")
	}
	next, err := old.Apply(*input)
	if err != nil {
		return err
	}
	j.records[key] = next.Clone()
	if j.saveFault == "after" {
		return errors.New("controlled lost Save ACK")
	}
	return nil
}

func (j *chatMutationJournal) Load(_ context.Context, key mutation.Identity) (*mutation.State, error) {
	j.loads++
	if j.afterLoad != nil {
		defer j.afterLoad()
	}
	old, ok := j.records[key]
	if !ok {
		return nil, nil
	}
	copy := old.Clone()
	return &copy, nil
}

type chatMutationNative struct {
	files.Unasked
	calls int
	after func()
	seen  computerstore.MutationRequest
}

func (n *chatMutationNative) Mutate(ctx context.Context, input computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	n.calls++
	n.seen = input
	if input.BeforePublish == nil {
		return nil, errors.New("missing original lease check")
	}
	if err := input.BeforePublish(ctx); err != nil {
		return nil, err
	}
	receipt := &computerstore.MutationReceipt{Operation: string(input.Operation.Kind()), RelativePath: input.Operation.Path()}
	var text string
	switch value := input.Operation.(type) {
	case mutation.Write:
		receipt.BeforeSHA256 = value.ExpectedSHA256
		text = value.Content
	case mutation.Edit:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		receipt.Replacements = uint32(len(value.Edits))
		for _, edit := range value.Edits {
			text += edit.NewText
		}
	case mutation.Remove:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		if n.after != nil {
			n.after()
		}
		return receipt, nil
	default:
		return nil, errors.New("unexpected controlled operation")
	}
	receipt.Bytes = uint64(len(text))
	digest := sha256.Sum256([]byte(text))
	receipt.AfterSHA256 = hex.EncodeToString(digest[:])
	if n.after != nil {
		n.after()
	}
	return receipt, nil
}

func chatMutationDependencies() (computerMutationDependencies, *chatMutationJournal, *chatMutationNative) {
	journal := &chatMutationJournal{records: map[mutation.Identity]mutation.State{}}
	native := &chatMutationNative{}
	return computerMutationDependencies{Repository: journal, Native: native, Digester: filesystem.Digester{}}, journal, native
}

// BuildID is the build these tests compose under; a test that changes it
// changes what it passes to composition and to Run.
var BuildID = "development"

// Run is the command line of the binary, set by serve_test.go.
var Run func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int

// The requests these tests make of the read intents' owner. Production reaches
// the same owner in process, through chat.readonly.*.
type (
	readIntentAdmission struct {
		Publication               wire.ComputerAuthorityPublication
		SessionId, TaskId, TurnId string
		WorkspaceIds              []string
	}
	readAccountConfirmation struct {
		Admission             intent.Receipt
		Observation           wire.BrowserAccountObservation
		ConfirmedPrincipalKey string
	}
	readApproved struct {
		Admission                intent.Receipt
		ApprovalId, PrincipalKey string
	}
	readSelection struct {
		Admission intent.Receipt
		Policy    wire.ChatModelPolicy
		Requested wire.ChatModelRequest
		Profiles  []wire.ChatBrowserModelProfile
	}
	readResolved struct {
		Admission  intent.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
	}
	readPromotion struct {
		Admission  intent.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
		Prompt     string
	}
	readWithdrawal struct{ Admission intent.Receipt }
	readWithdrawn  struct{ Admission intent.Receipt }
)

func (s *ComputerIngress) Admit(ctx context.Context, operation string, in readIntentAdmission) (*intent.Receipt, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	out, err := s.intents.Admit(ctx, intentsvc.AdmitCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication),
		SessionID: in.SessionId, TaskID: in.TaskId, TurnID: in.TurnId, WorkspaceIDs: in.WorkspaceIds, Digest: hex.EncodeToString(digest[:])})
	if err != nil {
		return nil, err
	}
	return &out.Receipt, nil
}

// requireUnshared proves through admission that the read intents were left
// without a Chat owner or a preview, and with taskID and turnID free. It
// publishes an approval that admits over a Store of its own and installs a
// controlled Chat owner, so ask it last.
func (s *ComputerIngress) requireUnshared(t *testing.T, taskID, turnID string) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	approval := authority.Approval{OwnerID: s.ownerID, ComputerID: s.computerID, Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &chatComputerStore{Repository: accessrepo.New(), approval: approval, clock: clock, revision: 1}
	store.PutApproval(approval)
	s.store = store
	fence, err := s.rootState().Withdraw()
	if err != nil {
		t.Fatal(err)
	}
	publication := wire.ComputerAuthorityPublication{Fence: strconv.FormatUint(fence, 10), StoreRevision: "1", Generation: "3"}
	withKnown(s, publication, approval.Clone())
	in := readIntentAdmission{Publication: s.receipt(), SessionId: "session", TaskId: taskID, TurnId: turnID, WorkspaceIds: []string{"work"}}
	if out, err := s.Admit(context.Background(), "probe-without-chat", in); out != nil || failure.Of(err) != failure.Refused || operationClaimed(s, "probe-without-chat") {
		t.Fatal("admitted or claimed without a Chat owner", out, err)
	}
	if err := intentsvc.Share(s.intents, admittingChat{}); err != nil {
		t.Fatal("a shared Chat host or a preview was left", err)
	}
	if err := intentsvc.Attach(s.intents, admittingChat{}); err != nil {
		t.Fatal(err)
	}
	if out, err := s.Admit(context.Background(), "probe-free-ids", in); err != nil || out == nil {
		t.Fatal("Task and Turn IDs were not left free", out, err)
	}
}

// admittingChat is a controlled Chat owner that admits every preview.
type admittingChat struct{}

func (admittingChat) Admit(context.Context, intent.Binding, string) (computerpeer.IntentOwner, error) {
	return admittedOwner{}, nil
}

type admittedOwner struct{ computerpeer.IntentOwner }

func (admittedOwner) Current() (computerpeer.CurrentTaskAdmission, error) { return nil, nil }

// Framed requests omit an absent operation ID.
func taskWireOptional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

type taskWireTestFrame struct {
	Method   string          `json:"method"`
	Response json.RawMessage `json:"response"`
}

// Every ordinary request on a framed test connection carries the next
// sequence under one connection nonce; a new connection starts again at 1.
const wireTestNonce = "c0000000-0000-4000-8000-000000000001"

func wireTestID(sequence int) string {
	return "desktop-call:" + wireTestNonce + ":" + strconv.Itoa(sequence)
}

type taskWireTestPeer struct {
	frames   []taskWireTestFrame
	t        *testing.T
	in       *io.PipeWriter
	out      *io.PipeReader
	sequence int
	scope    wire.Context
}

func taskWireTestConnectMethods(t *testing.T, methods map[string]envelope.Method, peer wire.Context) *taskWireTestPeer {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{BuildID: "task-fixture", ProfileID: peer.ProfileId, Generation: peer.BackendGeneration, Methods: methods})
	if err != nil {
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("CPU framed server did not close")
		}
	})
	p := &taskWireTestPeer{t: t, in: send, out: receive, scope: peer}
	response := p.call("core.handshake", "", fmt.Sprintf(`{"protocolMajor":2,"protocolMinor":0,"buildId":"task-fixture","profileId":%q}`, peer.ProfileId))
	if response.Result == nil || response.Result.Status != "ok" {
		t.Fatal("handshake", response)
	}
	return p
}

func (p *taskWireTestPeer) call(method, operation, body string) wire.Response {
	p.t.Helper()
	p.sequence++
	var scope *wire.Context
	if method != "core.handshake" {
		copy := p.scope
		scope = &copy
	}
	request := wire.Request{Jsonrpc: "2.0", Id: wireTestID(p.sequence), Method: method, Params: wire.Call{Context: scope, OperationId: taskWireOptional(operation), Body: json.RawMessage(body)}}
	raw, err := json.Marshal(request)
	if err != nil {
		p.t.Fatal(err)
	}
	if err = ipc.WriteFrame(p.in, raw); err != nil {
		p.t.Fatal("write", err)
	}
	raw, err = ipc.ReadFrame(p.out)
	if err != nil {
		p.t.Fatal("read", err)
	}
	if ipc.ValidateJSON(raw) != nil || wire.Validate("Response", raw) != nil {
		p.t.Fatal("invalid response", string(raw))
	}
	var response wire.Response
	if err = json.Unmarshal(raw, &response); err != nil {
		p.t.Fatal(err)
	}
	if response.Id == nil {
		// An unparseable frame names no request, so it consumed no sequence.
		p.sequence--
	}
	p.frames = append(p.frames, taskWireTestFrame{Method: method, Response: append(json.RawMessage(nil), raw...)})
	return response
}

// checkTimers are the timers of a connection check's owner: those of its newest
// settlement fire only when the test says, and no hold idles out.
type checkTimers struct{ tick, window chan time.Time }

func (c *checkTimers) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	// An idle time is asked beside the test, and never expires here.
	if after != 90*time.Second {
		return nil, func() bool { return true }
	}
	c.window = make(chan time.Time, 1)
	return c.window, func() bool { return true }
}
func (c *checkTimers) Ticker(time.Duration) (<-chan time.Time, func()) {
	c.tick = make(chan time.Time, 1)
	return c.tick, func() {}
}
