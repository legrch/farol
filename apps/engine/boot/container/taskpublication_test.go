package container

// Actual publication/current reader/Chat/Task/Codex composition. Only persistence,
// clock and physical provider are controlled CPU boundaries; no native startup.
import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/contracts/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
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
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands,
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

// The effects gate's membership. Every root entry that may publish, admit,
// renew, withdraw for continuity, retire or hold connector publication IO
// takes the gate first, so each waits while another holder has it and makes
// no claim. Deactivate, the Settings and Task reads, route selection, the
// renewal and connector currentness checks and a claim never take it.
func TestRootEffectsGateMembership(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, nil)
	root := p.ingress
	host := computerrepo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 1}
	guard := publication.NewGuard(root.root, &sync.Mutex{}, ctx, host, connectordesktop.PublicationFromWire(*receipt), 2)
	serialized := map[string]func() error{
		"publish": func() error {
			_, err := root.Publish(ctx, "gate-publish", publishing{})
			return err
		},
		"admit":   func() error { _, err := root.Admit(ctx, "gate-admit", readIntentAdmission{}); return err },
		"refresh": func() error { return renewal(root.root)(ctx) },
		"continuity": func() error {
			_, err := root.withdrawForContinuity(ctx, "gate-original", journal.Receipt{EffectID: "e", Digest: "d"})
			return err
		},
		"hold": func() error { return (&computerConnector{root: root}).HoldPublication(func() error { return nil }) },
		"promote": func() error {
			_, err := root.promoteRead(ctx, "gate-promote", readPromotion{})
			return err
		},
		"withdraw": func() error {
			_, err := root.withdrawRead(ctx, "gate-withdraw", readWithdrawal{})
			return err
		},
		"freeze": func() error { return root.freezeForRetirement(ctx) },
	}
	free := []func() error{
		func() error { _, err := root.Deactivate(ctx, "gate-deactivate"); return err },
		func() error {
			_, _ = SettingsSource(root.held, root.root).Approval(ctx, connectordesktop.PublicationFromWire(*receipt))
			return nil
		},
		func() error { _, _ = root.currentCodexAuthority(ctx, p.input.HostID, p.input.ScratchRoot); return nil },
		func() error { _, _ = root.route.Selected(); return nil },
		func() error { _ = root.withRenewalCurrent(ctx, nil, func() error { return nil }); return nil },
		func() error { return guard.WithConnectorCurrent(ctx, host, func(bool) error { return nil }) },
		func() error { return root.claim("gate-claim") },
	}
	root.held.Effects.Lock()
	done := make(chan string, len(serialized))
	for name, call := range serialized {
		go func() { _ = call(); done <- name }()
	}
	for i, call := range free {
		finished := make(chan error, 1)
		go func() { finished <- call() }()
		select {
		case err := <-finished:
			if err != nil {
				root.held.Effects.Unlock()
				t.Fatal("a read or withdrawal refused beside a held effects gate", i, err)
			}
		case <-time.After(10 * time.Second):
			root.held.Effects.Unlock()
			t.Fatal("a read or withdrawal waited for the effects gate", i)
		}
	}
	claims := operationClaims(root)
	select {
	case name := <-done:
		root.held.Effects.Unlock()
		t.Fatal("entry crossed a held effects gate", name)
	case <-time.After(20 * time.Millisecond):
	}
	if operationClaims(root) != claims {
		root.held.Effects.Unlock()
		t.Fatal("a waiting entry claimed")
	}
	root.held.Effects.Unlock()
	var finished []string
	for range serialized {
		select {
		case name := <-done:
			finished = append(finished, name)
		case <-time.After(10 * time.Second):
			t.Fatal("entries never finished after the gate was released", finished)
		}
	}
	if !operationClaimed(root, "gate-deactivate") || !operationClaimed(root, "gate-claim") {
		t.Fatal("the free entries did not claim")
	}
}

// rootClaimSite is which root locks the caller held when a claim began.
type rootClaimSite struct{ effects, fence, projection bool }

// rootClaimProbe is the root's claim gate with a witness, as P7's ledger
// probe: each claim records the root locks its caller holds, then takes the
// root state lock as the claim set's one gate.
type rootClaimProbe struct {
	root  *ComputerIngress
	sites []rootClaimSite // guarded by root.mu
	// claimed runs once, just after the next claim.
	claimed func()
}

func (g *rootClaimProbe) Lock() {
	site := rootClaimSite{effects: mutexHeld(g.root.held.Effects.(*sync.Mutex)), fence: mutexHeld(g.root.held.Fence.(*sync.Mutex)), projection: writeHeld(g.root.held.Projection.(*sync.RWMutex))}
	g.root.held.State.Lock()
	g.sites = append(g.sites, site)
}

func (g *rootClaimProbe) Unlock() {
	hook := g.claimed
	g.claimed = nil
	g.root.held.State.Unlock()
	if hook != nil {
		hook()
	}
}

func probeRootClaims(t *testing.T, root *ComputerIngress) *rootClaimProbe {
	t.Helper()
	probe := &rootClaimProbe{root: root}
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: probe, Revoked: root.revoked, Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	root.held.State.Lock()
	root.operations = claims
	root.held.State.Unlock()
	return probe
}

func (g *rootClaimProbe) take() []rootClaimSite {
	g.root.held.State.Lock()
	defer g.root.held.State.Unlock()
	sites := g.sites
	g.sites = nil
	return sites
}

// The lock order at each root claim. The claim gate is the root state lock,
// last in the order, and no claim runs inside the activation fence. Publish,
// a read-intent admission and the continuity withdrawal claim inside the effects
// gate; a renewal claims inside both the effects gate and the write-held
// approval projection; Deactivate and a connector Open claim outside both.
func TestRootClaimSitesKeepTheLockOrder(t *testing.T) {
	ctx := context.Background()
	effects := rootClaimSite{effects: true}
	t.Run("publish and admit", func(t *testing.T) {
		p := newTaskPublicationFixture(t)
		probe := probeRootClaims(t, p.ingress)
		receipt := p.publish(t, nil)
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{{}, effects}) {
			t.Fatal("Deactivate and Publish claim sites", got)
		}
		if _, err := p.ingress.Admit(ctx, "admit-site", readIntentAdmission{Publication: *receipt, SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{p.metadata.WorkspaceID}}); err != nil {
			t.Fatal(err)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{effects}) {
			t.Fatal("Admit claim site", got)
		}
	})
	t.Run("continuity", func(t *testing.T) {
		original := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		planned := journal.Receipt{EffectID: "withdraw-effect", Digest: strings.Repeat("a", 64)}
		root := withClaims(&ComputerIngress{store: &continuityReadFixture{original: original, planned: planned}})
		if _, err := root.rootState().Withdraw(); err != nil {
			t.Fatal(err)
		}
		probe := probeRootClaims(t, root)
		if _, err := root.withdrawForContinuity(ctx, original, planned); err != nil {
			t.Fatal(err)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{effects}) {
			t.Fatal("continuity claim site", got)
		}
	})
	t.Run("renewal", func(t *testing.T) {
		s, store, _, _ := renewalFixture(t, true)
		store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
		parts := connectorSlotHandle(t, s).Attachment()
		probe := probeRootClaims(t, s.root)
		if err := s.Renew(ctx, parts); err != nil || store.updates != 1 {
			t.Fatal("renewal", err, store.updates)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{{effects: true, projection: true}}) {
			t.Fatal("renewal claim site", got)
		}
	})
	t.Run("connector open", func(t *testing.T) {
		s, _, _, _, in := newConnectorFixture(t)
		t.Cleanup(func() { _ = s.Shutdown() })
		probe := probeRootClaims(t, s.root)
		connectorOpen(t, s, "open-site", in)
		if got := probe.take(); len(got) == 0 || got[0] != (rootClaimSite{}) {
			t.Fatal("connector Open claim site", got)
		}
	})
}

// publishOnce withdraws and publishes one request on the fixture's root.
func (p *taskPublicationFixture) publishOnce(t *testing.T, operation string, edit func(*publishing)) (*wire.ComputerAuthorityPublication, error) {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("once-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	request := publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence), Approval: p.approval}
	if edit != nil {
		edit(&request)
	}
	return p.ingress.Publish(context.Background(), operation, request)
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
	out, err := s.root.Publish(ctx, publication.PublishCommand{OperationID: operation, Prepare: func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}})
	if err != nil {
		return nil, err
	}
	receipt := connectordesktop.PublicationToWire(out.Publication)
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
