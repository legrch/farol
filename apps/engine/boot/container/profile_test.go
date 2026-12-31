package container

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  conversation.Turn
	task    *taskfixture.TaskIngressTestFixture
	input   CodexTaskTurn
	clients *codexclient.ProfileClients
	closed  atomic.Int32
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskfixture.TaskIngressTestSetupProfile(t, NewTaskIngress, drop, chat.ingress.Peer().ProfileId)
	x := &taskProfileTestFixture{chat: chat, parent: parent, task: f, clients: codexclient.NewNative().Clients}
	journal := &taskrepo.Profile{Journal: f.Store, Retire: func() error { x.closed.Add(1); return nil }}
	x.profile = NewTaskProfile(TaskLifetime(chat.ingress.Peer(), "owner", chat.ingress, journal, x.clients, &sync.Mutex{}, &atomic.Bool{}), chat.ingress, journal)
	followup := codexclient.FollowupQualification{Selection: f.Pipe.Selection, Witness: codexclient.FollowupSchemaWitness{Kind: codexclient.FollowupSchemaKind, Protocol: f.Pipe.Selection.Protocol, BaseSchemaSHA256: f.Pipe.Selection.SchemaSHA256, SchemaSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}}
	x.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: f.Pipe, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	x.input = CodexTaskTurn{Scope: f.Route.Selection(), Selection: f.Pipe.Selection, Followup: followup, Authority: f.Authority, ChatHandle: parent.ID, Parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = x.profile.Close(ctx)
	})
	return x
}

// CodexTaskTurn is one trusted Codex turn selection with its concrete values.
type CodexTaskTurn struct {
	Scope      task.CurrentBinding
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Interrupt  codexclient.InterruptQualification
	Authority  peerport.Authority
	Delivery   peerport.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

func (in CodexTaskTurn) turn() capability.ProfileTurn {
	return capability.ProfileTurn{Scope: in.Scope, Selection: codexclient.ProfileSelection{Selection: in.Selection, Followup: in.Followup, Interrupt: in.Interrupt},
		Authority: in.Authority, Delivery: in.Delivery, ChatHandle: in.ChatHandle, Parent: task.Parent(in.Parent)}
}

func (f *taskProfileTestFixture) selectTurn(t *testing.T, epoch uint64) *taskfixture.TaskIngress {
	t.Helper()
	in := f.input
	in.Scope.TaskEpoch = epoch
	if epoch > 1 {
		in.Scope.TurnID = "task-follow-up"
	}
	g, err := f.profile.SelectCodex(context.Background(), in.turn())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// retained is the lifetime's own copy of what it selected.
func (p *TaskProfile) retained(taskIDs ...string) *profile.RetainedResult {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{TaskIDs: taskIDs})
	return out
}

// ownedClients lists the purposes of the registered clients.
func (p *TaskProfile) ownedClients() []string {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{Clients: true})
	return out.Clients
}

// The profile that OpenTaskProfile opens holds the native journal alone, selects
// nothing by itself, and closes that same journal for reads and writes.
func TestNativeTaskProfileClosesItsOriginalJournal(t *testing.T) {
	_, runtime := retirementStorageFixture(t, false)
	chat := runtime.chat().conversations
	p, err := OpenTaskProfile(runtime.profile, chat.Peer(), chat.Owner(), chat, codexclient.NewNative().Clients)
	if err != nil {
		t.Fatal(err)
	}
	journal, ok := p.journal.Journal.(*taskrepo.Filesystem)
	if retained := p.retained(); !ok || p.journal.Retire == nil || retained.Tasks != 0 || retained.Routes != 0 || len(p.ownedClients()) != 0 {
		t.Fatal("original native journal/no-turn composition missing")
	}
	ctx := context.Background()
	if snapshot, err := journal.Read(ctx, "unclaimed-task"); err != nil || snapshot != nil {
		t.Fatal("fresh journal is not known empty", err)
	}
	if operation, err := journal.Lookup(ctx, "unclaimed-operation"); err != nil || operation != nil {
		t.Fatal("fresh journal has an unexpected operation", err)
	}
	if err := p.Close(ctx); err != nil || p.journal.Journal != journal {
		t.Fatal("Close failed or replaced the journal", err)
	}
	if _, err := journal.Read(ctx, "unclaimed-task"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original journal remained readable after Close", err)
	}
	if _, err := journal.Lookup(ctx, "unclaimed-operation"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original journal remained available after Close", err)
	}
	// Closed load must fence mutations before input validation or any claim.
	if admission, err := journal.Admit(ctx, task.Intent{}, 0, task.Task{}); admission != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original closed journal accepted admission", err)
	}
	if err := journal.Invalidate(ctx, repo.Snapshot{}); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original closed journal accepted invalidation", err)
	}
}

type taskPublicationStore struct {
	*chatComputerStore
	updates int
	unknown bool
}

func (s *taskPublicationStore) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	if ctx.Err() != nil || revision != s.revision {
		return errors.New("controlled stale publication")
	}
	s.updates++
	s.approval, s.revision = a.Clone(), s.revision+1
	s.PutApproval(a)
	if s.unknown {
		return &accessrepo.CommitFailure{Unknown: true}
	}
	return nil
}

type taskPublicationFixture struct {
	f        *taskProfileTestFixture
	ingress  *ComputerIngress
	store    *taskPublicationStore
	metadata sourcect.CodexSource
	approval authority.Approval
	sequence int
}

func newTaskPublicationFixture(t *testing.T) *taskPublicationFixture {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	f.task.Pipe.Selection.ApprovalPolicy = "on-request"
	x := f.task.Pipe.Selection
	i, store, _, _ := f.chat.computer(t)
	store.clock.now = x.GrantedAt.Add(time.Minute)
	p := &taskPublicationFixture{f: f, ingress: i, store: &taskPublicationStore{chatComputerStore: store}}
	i.store = p.store
	i.setKnown(nil)
	root := func(r task.Root) sourcect.Root {
		return sourcect.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	effort := x.Binding.Effort
	p.metadata = sourcect.CodexSource{ProjectID: x.Binding.ProjectID, WorkspaceID: x.Binding.WorkspaceID, Project: root(x.Binding.Project), Writer: root(x.Binding.Writer), ModelAlias: x.Binding.ModelAlias, Model: x.Binding.Model, Effort: &effort, ConfigDigest: x.Binding.ConfigDigest,
		ExecutablePath: x.ExecutablePath, ExecutableSHA256: x.ExecutableSHA256, Protocol: x.Protocol, BaseSchemaSHA256: strings.Repeat("e", 64), HandoffSchemaSHA256: x.SchemaSHA256,
		Followup:   &sourcect.Followup{Kind: codexclient.FollowupSchemaKind, Protocol: x.Protocol, BaseSchemaSHA256: x.SchemaSHA256, SchemaSHA256: strings.Repeat("d", 64)},
		SocketPath: x.SocketPath, ExpectedCodexHome: x.ExpectedCodexHome, Sandbox: x.Sandbox, ApprovalPolicy: x.ApprovalPolicy, GrantedAt: x.GrantedAt.Format(time.RFC3339Nano), ExpiresAt: x.ExpiresAt.Format(time.RFC3339Nano),
		HostGeneration: "3", ComputerGeneration: "7", GrantHostGeneration: "3", GrantComputerGeneration: "7", VerifiedWorkspaceID: x.Binding.WorkspaceID, VerifiedComputerGeneration: "7", Access: "write", ProjectBoundCreateStatus: true}
	p.approval = authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: x.Binding.WorkspaceID, Root: x.Binding.Writer.Path, Access: authority.WriteAccess,
			RootIdentity:       authority.RootIdentity{Device: x.Binding.Writer.Device, Inode: x.Binding.Writer.Inode},
			GitMetadata:        &authority.GitMetadata{GitDirectory: x.Binding.Writer.Path + "/.git", CommonDirectory: x.Binding.Writer.GitCommonDirectory},
			GitHistoryApproved: true}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.WorkspaceCommands,
		ExpiresAt: time.UnixMilli(x.ExpiresAt.Add(time.Hour).UnixMilli()).UTC()}
	return p
}

// These low-level publication/authority fixtures deliberately use controlled
// derived DTOs (including non-Settings IDs). Real owning-service derivation and
// closed raw-facts ingress are covered separately in taskcurrentsource_test.go.
type fixtureTaskSource struct{ result *sourcect.Response }

func (f fixtureTaskSource) Resolve(context.Context, sourcect.Request) (*sourcect.Response, error) {
	return f.result, nil
}

// sourceAnswer is the owner's answer over copies of a source and a read.
func sourceAnswer(source *sourcect.CodexSource, read *sourcect.ReadReference) *sourcect.Response {
	answer := &sourcect.Response{Status: "absent"}
	if source != nil || read != nil {
		answer.Status = "available"
	}
	if source != nil {
		copied := *source
		if copied.Effort != nil {
			copied.Effort = new(*copied.Effort)
		}
		if copied.Followup != nil {
			copied.Followup = new(*copied.Followup)
		}
		answer.Source = &copied
	}
	if read != nil {
		answer.Read = new(*read)
	}
	return answer
}

func (p *taskPublicationFixture) sourceFacts(t *testing.T, source *sourcect.CodexSource, read *sourcect.ReadReference) *documentpeer.DocumentFacts {
	t.Helper()
	p.ingress.taskCurrentSource = fixtureTaskSource{sourceAnswer(source, read)}
	return &documentpeer.DocumentFacts{Snapshot: []byte("{}")}
}

func (p *taskPublicationFixture) publish(t *testing.T, m *sourcect.CodexSource) *wire.ComputerAuthorityPublication {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.ingress.Publish(context.Background(), fmt.Sprintf("publish-%d", p.sequence), publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence), Approval: p.approval, Facts: p.sourceFacts(t, m, nil)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// withdrawn is what one withdrawal left at this root, as a publication over it
// names it.
type withdrawn struct{ Fence, StoreRevision string }

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*withdrawn, error) {
	out, err := s.root.Deactivate(ctx, publication.DeactivateCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	return &withdrawn{Fence: strconv.FormatUint(out.Fence, 10), StoreRevision: strconv.FormatUint(out.StoreRevision, 10)}, nil
}

// publishing is one publication of these tests, in the engine's own values.
type publishing struct {
	withdrawn
	SettingsRevision string
	Approval         authority.Approval
	Facts            *documentpeer.DocumentFacts
	Renewable        bool
}

// Publish publishes an approval at this root, with what Task derives from its
// facts, and answers with the receipt a window is shown.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in publishing) (*wire.ComputerAuthorityPublication, error) {
	publisher := publication.Publisher{Root: s.root, Prepare: func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}}
	out, err := publisher.Publish(ctx, publication.PublishCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out.Publication)
	return &receipt, nil
}

// currentCodexAuthority is the authority half of one current publication read.
func (s *ComputerIngress) currentCodexAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
	a, _, err := s.currentCodexPublication(ctx, hostID, scratch)
	return a, err
}

type taskReadVerifier struct {
	pipe  *taskfixture.TaskIngressTestPipe
	calls atomic.Int32
	hook  func(context.Context) error
}

func (v *taskReadVerifier) Verify(ctx context.Context, s codexclient.Selection) error {
	v.calls.Add(1)
	if v.hook != nil {
		if err := v.hook(ctx); err != nil {
			return err
		}
	}
	return v.pipe.Verify(ctx, s)
}

func (v *taskReadVerifier) VerifyJournal(ctx context.Context, s codexclient.Selection) error {
	return v.Verify(ctx, s)
}

type taskReadSourceFixture struct {
	publication  *taskPublicationFixture
	input        PublishedCodexReadSource
	verifier     *taskReadVerifier
	factories    atomic.Int32
	clocks       atomic.Int32
	clock        atomic.Int64
	grant        func(context.Context, task.Binding) error
	dispatch     func(context.Context, task.Intent) error
	client       *codexclient.Client // Test-only access, never returned by Root.
	chatRevision uint64
	chatEntries  int
}

// PublishedCodexReadSource is one publication and the trusted values a read
// over it is selected with.
type PublishedCodexReadSource struct {
	Current             *ComputerIngress
	HostID, ScratchRoot string
	// The identity the scratch owner qualified for ScratchRoot.
	ScratchDevice, ScratchInode uint64
	Verifier                    codexclient.SelectionVerifier
	Now                         func() time.Time
}

func (s PublishedCodexReadSource) read() codexclient.ProfileRead {
	return codexclient.ProfileRead{HostID: s.HostID, ScratchRoot: s.ScratchRoot, ScratchDevice: s.ScratchDevice, ScratchInode: s.ScratchInode, Verifier: func() codexclient.SelectionVerifier { return s.Verifier }, Now: s.Now}
}

// SelectPublishedCodexRead claims the lifetime's one read over the publication,
// with the claim composition makes for the selected read.
func (p *TaskProfile) SelectPublishedCodexRead(ctx context.Context, input PublishedCodexReadSource) (thread.Reader, error) {
	claimed := p.claimRead(input.Current.published, input.read())
	_, err := claimed.Claim(ctx, profile.ClaimCommand{})
	if err != nil {
		return nil, err
	}
	return claimed.Reader.(thread.Reader), nil
}

func newTaskReadSourceFixture(t *testing.T) *taskReadSourceFixture {
	t.Helper()
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata, &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"}); err != nil {
		t.Fatal(err)
	}
	f := &taskReadSourceFixture{publication: p, verifier: &taskReadVerifier{pipe: p.f.task.Pipe}}
	f.chatRevision, f.chatEntries = p.f.chat.journal.revision, len(p.f.chat.journal.entries)
	f.clock.Store(p.f.task.Pipe.Selection.GrantedAt.Add(time.Minute).UnixNano())
	// The scripted boundary accepts only the identity the scratch owner reports.
	p.f.task.Pipe.Selection.ScratchDevice, p.f.task.Pipe.Selection.ScratchInode = 7, 4
	f.input = PublishedCodexReadSource{Current: p.ingress, HostID: p.f.task.Pipe.Selection.Binding.HostID, ScratchRoot: p.f.task.Pipe.Selection.ScratchRoot, ScratchDevice: 7, ScratchInode: 4, Verifier: f.verifier, Now: func() time.Time {
		f.clocks.Add(1)
		return time.Unix(0, f.clock.Load()).UTC()
	}}
	// Use the existing profile factory seam and original concrete CPU client.
	factory := p.f.clients.New
	p.f.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		f.factories.Add(1)
		f.grant, f.dispatch = grant, dispatch
		client, err := factory(selected, grant, dispatch)
		f.client = client
		return client, err
	}
	// Script an already stored completed turn; no Create/Continue establishes it.
	p.f.task.Pipe.Turns = []taskfixture.TaskIngressTestTurn{{ID: "turn-1", Status: "completed"}}
	return f
}

func (f *taskReadSourceFixture) selectReader(t *testing.T) thread.Reader {
	t.Helper()
	r, err := f.publication.f.profile.SelectPublishedCodexRead(context.Background(), f.input)
	if err != nil || r == nil {
		t.Fatal("read selection failed", err)
	}
	return r
}
