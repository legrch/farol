package container

// Actual publication/current reader/Chat/Task/Codex composition. Only persistence,
// clock and physical provider are controlled CPU boundaries; no native startup.
import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
)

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
	selector *TaskSelector
	ingress  *ComputerIngress
	store    *taskPublicationStore
	metadata sourcect.CodexSource
	input    PublishedCodexTaskSource
	approval authority.Approval
	sequence int
}

func newTaskPublicationFixture(t *testing.T) *taskPublicationFixture {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	f.task.pipe.selection.ApprovalPolicy = "on-request"
	x := f.task.pipe.selection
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
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	p.selector, err = newTaskSelector(surface)
	if err != nil {
		t.Fatal(err)
	}
	p.input = PublishedCodexTaskSource{Current: i, HostID: x.Binding.HostID, ScratchRoot: x.ScratchRoot, Verifier: f.task.pipe, Now: func() time.Time { return x.GrantedAt.Add(time.Minute) }, ChatHandle: f.input.ChatHandle, Parent: f.input.Parent}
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

func (p *taskPublicationFixture) read() (codexclient.AuthoritySnapshot, error) {
	return p.ingress.currentCodexAuthority(context.Background(), p.input.HostID, p.input.ScratchRoot)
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

// PublishedCodexTaskSource contains trusted Root-held lifetime inputs, not wire
// authority. HostID and private scratch stay fixed for the selected host.
type PublishedCodexTaskSource struct {
	Current             *ComputerIngress
	HostID, ScratchRoot string
	Verifier            codexclient.SelectionVerifier
	Now                 func() time.Time
	Delivery            peer.Delivery
	ChatHandle          string
	Parent              controlct.Parent
}

func (s *TaskSelector) BeginPublishedCodex(ctx context.Context, input PublishedCodexTaskSource) (*wire.TaskHandle, error) {
	c := s.surface.profile.PublishedCodexTurn(input.Current.published, codexclient.PublishedTurn{HostID: input.HostID, ScratchRoot: input.ScratchRoot, Verifier: input.Verifier, Now: input.Now})
	c.Delivery, c.ChatHandle, c.Parent = input.Delivery, input.ChatHandle, task.Parent(input.Parent)
	return taskSelectorHandle(s.selector.Published(ctx, c))
}
