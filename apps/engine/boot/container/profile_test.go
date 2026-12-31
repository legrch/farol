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

	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskProfileTestFixture struct {
	profile capability.Profile
	journal *taskrepo.Profile
	chat    *chatComputerFixture
	parent  heldTurn
	task    *taskfixture.TaskIngressTestFixture
	clients *codexclient.ProfileClients
	closed  atomic.Int32
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskfixture.TaskIngressTestSetupProfile(t, drop, chat.ingress.Peer().ProfileId)
	x := &taskProfileTestFixture{chat: chat, parent: parent, task: f, clients: codexclient.NewNative().Clients}
	x.journal = &taskrepo.Profile{Journal: f.Store, Retire: func() error { x.closed.Add(1); return nil }}
	x.profile = taskProfileOver(t, chat.ingress, x.journal, x.clients)
	x.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: f.Pipe, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = x.profile.Close(ctx)
	})
	return x
}

// taskProfileOver serves journal with clients as OpenProfile serves the native
// one.
func taskProfileOver(t *testing.T, chat *ChatIngress, journal repo.ProfileJournal, clients clientport.ProfileClients) capability.Profile {
	t.Helper()
	turns, err := turn.New(intent.Fingerprint, progress.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		t.Fatal(err)
	}
	peer := chat.Peer()
	made, err := profilecap.New(profilecap.Dependencies{OwnerID: "owner", ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return parentpeer.Bound(peer, "owner", chat, envelope.ValidateValue, envelope.ValidID) },
		Journal: journal, Clients: clients, Turns: turns, Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} },
		Missing: taskchild.Missing})
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// The profile that OpenProfile opens holds the native journal alone, selects
// nothing by itself, and closes that same journal for reads and writes.
func TestNativeTaskProfileClosesItsOriginalJournal(t *testing.T) {
	_, runtime := retirementStorageFixture(t, false)
	chat := runtime.chat().conversations
	clients := codexclient.NewNative().Clients
	clients.New = func(codexclient.ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		t.Fatal("the profile constructed a client by itself")
		return nil, nil
	}
	p, err := OpenProfile(runtime.profile, chat.Peer(), chat.Owner(), chat, clients)
	if err != nil {
		t.Fatal(err)
	}
	held, ok := p.Journal().(*taskrepo.Profile)
	if !ok {
		t.Fatal("original native journal/no-turn composition missing")
	}
	journal, ok := held.Journal.(*taskrepo.Filesystem)
	if !ok || held.Retire == nil {
		t.Fatal("original native journal/no-turn composition missing")
	}
	ctx := context.Background()
	if snapshot, err := journal.Read(ctx, "unclaimed-task"); err != nil || snapshot != nil {
		t.Fatal("fresh journal is not known empty", err)
	}
	if operation, err := journal.Lookup(ctx, "unclaimed-operation"); err != nil || operation != nil {
		t.Fatal("fresh journal has an unexpected operation", err)
	}
	if err := p.Close(ctx); err != nil || held.Journal != journal {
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

// sourceAnswer is the owner's answer over a copy of a source.
func sourceAnswer(source *sourcect.CodexSource) *sourcect.Response {
	answer := &sourcect.Response{Status: "absent"}
	if source != nil {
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
	return answer
}

func (p *taskPublicationFixture) sourceFacts(t *testing.T, source *sourcect.CodexSource) *documentpeer.DocumentFacts {
	t.Helper()
	p.ingress.taskCurrentSource = fixtureTaskSource{sourceAnswer(source)}
	return &documentpeer.DocumentFacts{Snapshot: []byte("{}")}
}

func (p *taskPublicationFixture) publish(t *testing.T, m *sourcect.CodexSource) *wire.ComputerAuthorityPublication {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.ingress.Publish(context.Background(), fmt.Sprintf("publish-%d", p.sequence), publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence), Approval: p.approval, Facts: p.sourceFacts(t, m)})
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
	fence, revision, err := s.root.Deactivate(ctx, operation)
	if err != nil {
		return nil, err
	}
	return &withdrawn{Fence: strconv.FormatUint(fence, 10), StoreRevision: strconv.FormatUint(revision, 10)}, nil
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
	prepare := func(ctx context.Context) (*publicationrules.Prepared, error) {
		carried, err := TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publicationrules.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}
	out, err := s.root.Publish(ctx, operation, prepare)
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out)
	return &receipt, nil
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

// taskReadSourceFixture is a publication with the check and the scratch
// directory the handoff reads it with.
type taskReadSourceFixture struct {
	publication *taskPublicationFixture
	verifier    *taskReadVerifier
	scratchRoot string
}

func newTaskReadSourceFixture(t *testing.T) *taskReadSourceFixture {
	t.Helper()
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
		t.Fatal(err)
	}
	// The scripted boundary accepts only the identity the scratch owner reports.
	p.f.task.Pipe.Selection.ScratchDevice, p.f.task.Pipe.Selection.ScratchInode = 7, 4
	return &taskReadSourceFixture{publication: p, verifier: &taskReadVerifier{pipe: p.f.task.Pipe}, scratchRoot: p.f.task.Pipe.Selection.ScratchRoot}
}
