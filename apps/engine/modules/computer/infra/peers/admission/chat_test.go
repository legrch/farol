package admission

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	chatct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/files"
)

// These are injected published-contract doubles, not real Chat owners.
// Their gates/persistence errors prove adapter mapping/protocol only. They do
// not prove actual admission, no-IO owner entry, a journal or production wiring.
type sourceFixture[T any] struct {
	gate       sync.Mutex
	binding    *T
	failure    error
	callbacks  int
	swallow    bool
	afterError error
	before     func()
	entries    int
}

func (f *sourceFixture[T]) WithCurrent(_ context.Context, inspect func(*T) error) error {
	f.gate.Lock()
	defer f.gate.Unlock()
	f.entries++
	if f.failure != nil {
		return f.failure
	}
	if f.before != nil {
		f.before()
	}
	for range f.callbacks {
		var out *T
		if f.binding != nil {
			copy := *f.binding
			out = &copy
		}
		if err := inspect(out); err != nil && !f.swallow {
			return err
		}
	}
	return f.afterError
}
func (f *sourceFixture[T]) absent() {
	f.gate.Lock()
	defer f.gate.Unlock()
	f.binding = nil
}
func (f *sourceFixture[T]) fail(err error) {
	f.gate.Lock()
	defer f.gate.Unlock()
	f.failure = err
}
func (f *sourceFixture[T]) protocol(calls int, swallow bool) {
	f.callbacks, f.swallow = calls, swallow
}
func (f *sourceFixture[T]) after(err error)       { f.afterError = err }
func (f *sourceFixture[T]) onEntry(before func()) { f.before = before }
func (f *sourceFixture[T]) mutex() *sync.Mutex    { return &f.gate }
func (f *sourceFixture[T]) calls() int            { return f.entries }

type control interface {
	absent()
	fail(error)
	protocol(int, bool)
	after(error)
	onEntry(func())
	mutex() *sync.Mutex
	calls() int
}
type peerFixture struct {
	peer                              peerport.CurrentTaskAdmission
	owner                             control
	mismatch, unsettled, cancellation error
}

func selected() authority.Binding {
	return authority.Binding{Identity: authority.Identity{OwnerID: "owner",
		SessionID: "authority-session", TaskID: "selected-task", TaskEpoch: 9007199254740993},
		ParticipantID: "participant", TurnID: "selected-turn"}
}
func selectedPeer() peerFixture {
	b := selected()
	current := chatct.TaskBinding{OwnerID: b.OwnerID, SessionID: b.SessionID,
		TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	owner := &sourceFixture[chatct.TaskBinding]{binding: &current, callbacks: 1}
	return peerFixture{peer: &Chat{current: owner}, owner: owner,
		mismatch:     &chatct.Failure{Code: "CHAT_ADMISSION_MISMATCH", Source: "task-admission", Retry: "never"},
		unsettled:    &chatct.Failure{Code: "CHAT_ADMISSION_UNSETTLED", Source: "task-admission", Retry: "never"},
		cancellation: &chatct.Failure{Code: "CHAT_ADMISSION_CANCELLED", Source: "task-admission", Retry: "never"}}
}
func requireFailure(t *testing.T, err error, code, source string) {
	t.Helper()
	var f *authority.Failure
	if !errors.As(err, &f) || f.Code != code || f.Source != source || f.Retry != "never" {
		t.Fatalf("want %s/%s/never, got %v", code, source, err)
	}
}

func TestPublishedBindingCopiesEveryFieldUnderTheSelectedGate(t *testing.T) {
	f := selectedPeer()
	for range 2 {
		err := f.peer.WithCurrent(context.Background(), func(b *authority.Binding) error {
			if f.owner.mutex().TryLock() {
				f.owner.mutex().Unlock()
				t.Fatal("inspection escaped the source owner gate")
			}
			if b == nil || *b != selected() {
				t.Fatal("mapping lost owner/session/task/epoch/participant/turn", b)
			}
			*b = authority.Binding{}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if f.owner.calls() != 2 {
		t.Fatal("current source was cached")
	}
}

func TestKnownAbsenceAndUnsettledOwnerNeverReusePreviousPositive(t *testing.T) {
	f := selectedPeer()
	if err := f.peer.WithCurrent(context.Background(), func(b *authority.Binding) error {
		if b == nil {
			t.Fatal("missing first fixture binding")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.owner.absent()
	if err := f.peer.WithCurrent(context.Background(), func(b *authority.Binding) error {
		if b != nil {
			t.Fatal("cached positive survived revocation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.owner.fail(f.unsettled)
	requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
		t.Fatal("unsettled owner became absent or positive")
		return nil
	}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

func TestOwnerFailuresUseExistingClosedComputerVocabulary(t *testing.T) {
	for _, failure := range []string{"mismatch", "unsettled", "cancelled", "raw", "future"} {
		t.Run(failure, func(t *testing.T) {
			f := selectedPeer()
			code, source := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"
			err := errors.New("private owner persistence diagnostic")
			switch failure {
			case "mismatch":
				err, code, source = f.mismatch, "AUTHORITY_TASK_MISMATCH", "task-grant"
			case "unsettled":
				err = f.unsettled
			case "cancelled":
				err, code, source = f.cancellation, "WORKSPACE_REQUEST_CANCELLED", "native-workspace"
			case "future":
				err = &chatct.Failure{Code: "FUTURE_OWNER_CODE", Source: "private", Retry: "later"}
			}
			f.owner.fail(fmt.Errorf("wrapped owner failure: %w", err))
			requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
				t.Fatal("failed owner inspected")
				return nil
			}), code, source)
		})
	}
}

func TestConsumerRejectionsRemainOriginalIncludingUnknown(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(fmt.Sprintf("absent=%v", absent), func(t *testing.T) {
			f := selectedPeer()
			if absent {
				f.owner.absent()
			}
			f.owner.protocol(2, true)
			f.owner.after(errors.New("later source failure"))
			unknown := fmt.Errorf("retained uncertainty: %w",
				authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
			if got := f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
				return unknown
			}); got != unknown {
				t.Fatal("original consumer unknown replaced", got)
			}
		})
	}
}

func TestBrokenProtocolOrFailureAfterInspectionCannotBecomeSuccess(t *testing.T) {
	for _, calls := range []int{0, 2} {
		t.Run(fmt.Sprintf("calls=%d", calls), func(t *testing.T) {
			f := selectedPeer()
			f.owner.protocol(calls, true)
			inspected := 0
			requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
				inspected++
				return nil
			}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			if inspected > 1 {
				t.Fatal("consumer was called twice")
			}
		})
	}
	t.Run("late owner failure", func(t *testing.T) {
		f := selectedPeer()
		f.owner.after(errors.New("private post-inspection failure"))
		requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
			return nil
		}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	})
}

func TestCancellationAndInvalidInspectionNeverAdmit(t *testing.T) {
	for _, stage := range []string{"before", "at owner entry", "after inspection"} {
		t.Run(stage, func(t *testing.T) {
			f := selectedPeer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if stage == "before" {
				cancel()
			}
			if stage == "at owner entry" {
				f.owner.onEntry(cancel)
			}
			requireFailure(t, f.peer.WithCurrent(ctx, func(*authority.Binding) error {
				if stage != "after inspection" {
					t.Fatal("cancelled caller inspected")
				}
				cancel()
				return nil
			}), "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
			if stage == "before" && f.owner.calls() != 0 {
				t.Fatal("cancelled caller entered owner")
			}
		})
	}
	f := selectedPeer()
	requireFailure(t, f.peer.WithCurrent(nil, func(*authority.Binding) error {
		t.Fatal("nil context inspected")
		return nil
	}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	requireFailure(t, f.peer.WithCurrent(context.Background(), nil),
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	if f.owner.calls() != 0 {
		t.Fatal("invalid call entered owner")
	}
}

func TestProductionConstructorRequiresAPublishedOwnerButCreatesNoAdmission(t *testing.T) {
	if out, err := NewChat(nil); out != nil || err == nil {
		t.Fatal("nil Chat source constructed")
	}
	// Non-nil published contracts without app owners can be wrapped, but cannot
	// provide positive admission. Tests do not import neighbor app/domain/infra.
	chat, err := NewChat(chatct.New(nil))
	if err != nil {
		t.Fatal(err)
	}
	var nilChat *Chat
	for _, current := range []peerport.CurrentTaskAdmission{chat, nilChat, &Chat{}} {
		requireFailure(t, current.WithCurrent(context.Background(), func(*authority.Binding) error {
			t.Fatal("construction became positive authority")
			return nil
		}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
}

// All owners, qualification stages and native responses in this file are
// in-memory injected doubles. Actual Computer app/contracts/lease code runs,
// but no native filesystem, process, provider, durable owner or boot route does.
type controlledClock struct{ now time.Time }

func (c *controlledClock) Now() time.Time { return c.now }

type snapshotFixture struct {
	gate        sync.Mutex
	participant authority.Participant
	approval    authority.Approval
	qualified   bool
}

func (f *snapshotFixture) WithSnapshot(_ context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	// Simulated qualification precedes Computer gate entry. This is not IO.
	f.qualified = true
	defer func() { f.qualified = false }()
	f.gate.Lock()
	defer f.gate.Unlock()
	if id != f.participant.ParticipantID {
		return unavailable()
	}
	p, a := f.participant.Clone(), f.approval.Clone()
	return inspect(port.AccessSnapshot{Participant: &p, Approval: &a})
}

type workspaceFixture struct {
	files.Unasked
	t          *testing.T
	access     *snapshotFixture
	owner      control
	calls      int
	afterFirst func()
}

func (f *workspaceFixture) observe() {
	f.t.Helper()
	if !f.access.gate.TryLock() {
		f.t.Fatal("workspace IO entered Computer gate")
	}
	f.access.gate.Unlock()
	if !f.owner.mutex().TryLock() {
		f.t.Fatal("workspace IO entered chat-owner gate")
	}
	f.owner.mutex().Unlock()
	f.calls++
	if f.calls == 1 && f.afterFirst != nil {
		f.afterFirst()
	}
}
func (f *workspaceFixture) Read(_ context.Context, r client.ReadRequest) (*client.ReadResponse, error) {
	f.observe()
	if r.Workspace.Root != "/work" {
		f.t.Fatal("foreign descriptor")
	}
	return &client.ReadResponse{Text: "fixture rules", Bytes: 13, SHA256: strings.Repeat("a", 64), Physical: testWitness, ApprovedPhysical: testWitness}, nil
}
func (f *workspaceFixture) List(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
	f.observe()
	return &client.ListResponse{Binding: &client.DirectoryBinding{
		RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot, Physical: testWitness, ApprovedPhysical: testWitness}}, nil
}

// Preserve the same injected authority-change hook for discovery inspection.
func (w *workspaceFixture) Inspect(ctx context.Context, r client.ListRequest) (*client.DirectoryBinding, error) {
	out, err := w.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

type readFixture struct {
	peer      peerFixture
	access    *snapshotFixture
	clock     *controlledClock
	execution *executionsvc.Capability
	lease     *executionsvc.Lease
	native    *workspaceFixture
	reads     leasedReads
}

func readonly(t *testing.T, operation string) readFixture {
	t.Helper()
	f := selectedPeer()
	clock := &controlledClock{now: time.UnixMilli(1700000000000)}
	b := selected()
	approval := authority.Approval{OwnerID: b.OwnerID, ComputerID: "computer", Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work",
			Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	grant, err := authority.Derive(approval, authority.Admission{Identity: b.Identity,
		AuthorityID: "authority", ComputerID: approval.ComputerID, ComputerGeneration: approval.Generation,
		Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work",
			Mode: authority.Subtree, Access: authority.ReadAccess}},
			Capabilities: []authority.Capability{authority.Read, authority.List},
			Network:      authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Second)}}, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID: b.ParticipantID, Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	access := &snapshotFixture{participant: *participant, approval: approval}
	f.owner.onEntry(func() {
		if !access.qualified {
			t.Fatal("owner entered before simulated qualification")
		}
		if access.gate.TryLock() {
			access.gate.Unlock()
			t.Fatal("owner entered before Computer snapshot gate")
		}
	})
	leased, err := executionsvc.New(access, f.peer, clock, connectordomain.ExecutionCeiling{
		Participant: *participant, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	// Startup outer TTL has expired; independently current injected owners
	// permit time-only reissue. No real chat admission is inferred from this.
	clock.now = clock.now.Add(2 * time.Second)
	capability := authority.List
	if operation == "read" {
		capability = authority.Read
	}
	lease, err := leased.Admit(context.Background(), capability)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Binding() != b || !lease.Deadline().Equal(clock.Now().Add(15*time.Second)) {
		t.Fatal("lease lost fixed budget or selected binding")
	}
	native := &workspaceFixture{t: t, access: access, owner: f.owner}
	service, err := workspacesvc.For(workspacesvc.New(workspacesvc.Dependencies{Workspace: native, Clock: clock}), lease)
	if err != nil {
		t.Fatal(err)
	}
	return readFixture{f, access, clock, leased, lease.(*executionsvc.Lease), native, service}
}
func invoke(t *testing.T, f readFixture, operation string) (bool, error) {
	t.Helper()
	switch operation {
	case "read":
		out, err := f.reads.Read(context.Background(), workspacesvc.ReadQuery{WorkspaceID: "work", RelativePath: "README.md"})
		if err == nil && (out == nil || out.Text != "fixture rules") {
			t.Fatal("wrong read fixture result")
		}
		return out != nil, disclosed(err)
	case "catalogue":
		out, err := f.reads.Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
		if err == nil && (out == nil || len(out.Workspaces) != 1 || out.Workspaces[0].WorkspaceID != "work") {
			t.Fatal("wrong catalogue fixture result")
		}
		return out != nil, disclosed(err)
	case "bootstrap":
		out, err := f.reads.Bootstrap(context.Background(), workspacesvc.BootstrapQuery{WorkspaceID: "work", RelativeDirectory: "."})
		if err == nil {
			if out == nil || !out.Complete || len(out.Instructions) != 1 {
				t.Fatal("wrong bootstrap fixture result")
			}
			rules, ok := out.Instructions[0].(workspacesvc.ReadInstruction)
			if !ok || rules.Text != "fixture rules" || rules.RelativePath != "AGENTS.md" {
				t.Fatal("wrong bootstrap instruction mapping")
			}
		}
		return out != nil, disclosed(err)
	default:
		t.Fatal("unknown operation fixture")
		return false, nil
	}
}

// disclosed is err as the module boundary publishes it.
func disclosed(err error) error {
	if err == nil {
		return nil
	}
	return workspacedomain.Disclosed(err)
}

// leasedReads is what these tests ask of the service under one lease.
type leasedReads interface {
	Read(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)
	List(context.Context, workspacesvc.ListQuery) (*workspacesvc.ListResult, error)
	Bootstrap(context.Context, workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error)
	Catalogue(context.Context, workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error)
}

func requireContractFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *workspacedomain.Failure
	if !errors.As(err, &failure) || failure.Code != code || failure.Retry != "never" {
		t.Fatalf("want published %s/never, got %v", code, err)
	}
}

func TestSelectedChatComposesWithOneReadonlyLeaseOutsideOwnerGates(t *testing.T) {
	for _, operation := range []string{"read", "catalogue", "bootstrap"} {
		t.Run(operation, func(t *testing.T) {
			f := readonly(t, operation)
			deadline := f.lease.Deadline()
			if present, err := invoke(t, f, operation); err != nil || !present {
				t.Fatal(err)
			}
			if f.native.calls == 0 || !f.lease.Deadline().Equal(deadline) {
				t.Fatal("missing workspace calls or reminted deadline")
			}
		})
	}
}
func TestOwnerAndFixedDeadlineChangesAfterIODiscardAllCollectedOutput(t *testing.T) {
	for _, operation := range []string{"read", "catalogue", "bootstrap"} {
		for _, change := range []string{"revoke", "mismatch", "unsettled", "generation", "deadline"} {
			t.Run(operation+"/"+change, func(t *testing.T) {
				f := readonly(t, operation)
				code := "AUTHORITY_TASK_MISMATCH"
				switch change {
				case "revoke":
					f.native.afterFirst = f.peer.owner.absent
				case "mismatch":
					f.native.afterFirst = func() { f.peer.owner.fail(f.peer.mismatch) }
				case "unsettled":
					code = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
					f.native.afterFirst = func() { f.peer.owner.fail(f.peer.unsettled) }
				case "generation":
					code = "AUTHORITY_COMPUTER_MISMATCH"
					f.native.afterFirst = func() {
						f.access.gate.Lock()
						f.access.approval.Generation++
						f.access.gate.Unlock()
					}
				case "deadline":
					code = "AUTHORITY_EXPIRED"
					f.native.afterFirst = func() { f.clock.now = f.lease.Deadline() }
				}
				present, err := invoke(t, f, operation)
				if present || f.native.calls != 1 {
					t.Fatal("stale output escaped or native call retried")
				}
				requireContractFailure(t, err, code)
			})
		}
	}
}
func TestRequestTaskIDsCannotSelectAdmissionOrReachWorkspace(t *testing.T) {
	f := readonly(t, "read")
	// The route compares what a request expects with the admission it
	// takes; only the selected binding gets a lease to read under.
	expected := selected()
	expected.TaskID = "request-selected-other-task"
	lease, err := f.execution.Select(context.Background(), expected, authority.Read)
	if lease != nil || f.native.calls != 0 {
		t.Fatal("body selected native admission")
	}
	requireContractFailure(t, workspacedomain.Disclosed(err), "AUTHORITY_TASK_MISMATCH")
}
func TestAnotherReissueCannotExtendFirstPeerBoundLease(t *testing.T) {
	f := readonly(t, "read")
	deadline := f.lease.Deadline()
	f.clock.now = f.clock.now.Add(10 * time.Second)
	second, err := f.execution.Admit(context.Background(), authority.Read)
	if err != nil || !second.Deadline().Equal(f.clock.Now().Add(15*time.Second)) {
		t.Fatal(err)
	}
	f.clock.now = deadline
	present, err := invoke(t, f, "read")
	if present || f.native.calls != 0 || !f.lease.Deadline().Equal(deadline) {
		t.Fatal("expired first operation was renewed")
	}
	requireContractFailure(t, err, "AUTHORITY_EXPIRED")
	if err := second.WithSnapshot(context.Background(), selected().ParticipantID,
		func(port.AccessSnapshot) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = port.Root{Path: "/work", Device: "1", Inode: "2"}
