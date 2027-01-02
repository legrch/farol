package task_test

// Actual publication/current reader/Chat/Task/Codex composition. Only persistence,
// clock and physical provider are controlled CPU boundaries; no native startup.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	publicationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	taskdomain "github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type taskPublicationStore struct {
	*chatComputerStore
	updates int
	unknown bool
}

func (s *taskPublicationStore) UpdateApproval(ctx context.Context, p repoport.ApprovalParams) error {
	if ctx.Err() != nil || p.Revision != s.revision {
		return errors.New("controlled stale publication")
	}
	s.updates++
	s.approval, s.revision = p.Approval.Clone(), s.revision+1
	s.PutApproval(p.Approval)
	if s.unknown {
		return &accessrepo.CommitFailure{Unknown: true}
	}
	return nil
}

type taskPublicationFixture struct {
	f        *taskProfileTestFixture
	ingress  *ComputerIngress
	store    *taskPublicationStore
	metadata sourcepeer.CodexSource
	input    publishedRoute
	grant    authority.Approval
	sequence int
}

func newTaskPublicationFixture(t *testing.T) *taskPublicationFixture {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	f.task.Pipe.Selection.ApprovalPolicy = "on-request"
	x := f.task.Pipe.Selection
	i, store, _, _ := f.chat.unpublished(t)
	store.clock.now = x.GrantedAt.Add(time.Minute)
	p := &taskPublicationFixture{
		f:       f,
		ingress: i,
		store:   &taskPublicationStore{chatComputerStore: store},
	}
	i.store = p.store
	root := func(r task.Root) sourcepeer.Root {
		return sourcepeer.Root{
			Path:               r.Path,
			Device:             r.Device,
			Inode:              r.Inode,
			GitCommonDirectory: r.GitCommonDirectory,
		}
	}
	effort := x.Binding.Effort
	p.metadata = sourcepeer.CodexSource{
		ProjectID:           x.Binding.ProjectID,
		WorkspaceID:         x.Binding.WorkspaceID,
		Project:             root(x.Binding.Project),
		Writer:              root(x.Binding.Writer),
		ModelAlias:          x.Binding.ModelAlias,
		Model:               x.Binding.Model,
		Effort:              &effort,
		ConfigDigest:        x.Binding.ConfigDigest,
		ExecutablePath:      x.ExecutablePath,
		ExecutableSHA256:    x.ExecutableSHA256,
		Protocol:            x.Protocol,
		BaseSchemaSHA256:    strings.Repeat("e", 64),
		HandoffSchemaSHA256: x.SchemaSHA256,
		Followup: &sourcepeer.Followup{
			Kind:             codexclient.FollowupSchemaKind,
			Protocol:         x.Protocol,
			BaseSchemaSHA256: x.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("d", 64),
		},
		SocketPath:                 x.SocketPath,
		ExpectedCodexHome:          x.ExpectedCodexHome,
		Sandbox:                    x.Sandbox,
		ApprovalPolicy:             x.ApprovalPolicy,
		GrantedAt:                  x.GrantedAt.Format(time.RFC3339Nano),
		ExpiresAt:                  x.ExpiresAt.Format(time.RFC3339Nano),
		HostGeneration:             "3",
		ComputerGeneration:         "7",
		GrantHostGeneration:        "3",
		GrantComputerGeneration:    "7",
		VerifiedWorkspaceID:        x.Binding.WorkspaceID,
		VerifiedComputerGeneration: "7",
		Access:                     "write",
		ProjectBoundCreateStatus:   true,
	}
	p.grant = authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: x.Binding.WorkspaceID,
			Root:        x.Binding.Writer.Path,
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: x.Binding.Writer.Device,
				Inode:  x.Binding.Writer.Inode,
			},
			GitMetadata: &authority.GitMetadata{
				GitDirectory:    x.Binding.Writer.Path + "/.git",
				CommonDirectory: x.Binding.Writer.GitCommonDirectory,
			},
			GitHistoryApproved: true,
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write, authority.Shell},
		Network:      authority.ApprovedNetwork,
		Commands:     authority.FullCommands,
		ExpiresAt:    time.UnixMilli(x.ExpiresAt.Add(time.Hour).UnixMilli()).UTC(),
	}
	p.input = publishedRoute{
		HostID:      x.Binding.HostID,
		ScratchRoot: x.ScratchRoot,
		Now:         func() time.Time { return x.GrantedAt.Add(time.Minute) },
	}
	return p
}

// publishedRoute is where the fixture's publication is read.
type publishedRoute struct {
	HostID      string
	ScratchRoot string
	Now         func() time.Time
}

// These low-level publication/authority fixtures deliberately use controlled
// derived DTOs (including non-Settings IDs). Real owning-service derivation and
// closed raw-facts ingress are covered separately in taskcurrentsource_test.go.
type fixtureTaskSource struct {
	result *sourcepeer.Response
}

func (f fixtureTaskSource) Resolve(context.Context, sourcepeer.Request) (*sourcepeer.Response, error) {
	return f.result, nil
}

// sourceAnswer is the owner's answer over a copy of a source.
func sourceAnswer(metadata *sourcepeer.CodexSource) *sourcepeer.Response {
	answer := &sourcepeer.Response{Status: "absent"}
	if metadata != nil {
		answer.Status = "available"
	}
	if metadata != nil {
		copied := *metadata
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

// derivedPublication is what a publication carries of a source under one
// approval.
func derivedPublication(p *taskPublicationFixture, metadata *sourcepeer.CodexSource, grant authority.Approval) (*publication.Publication, error) {
	owner := publicationpeer.Sources{Owner: fixtureTaskSource{sourceAnswer(metadata)}}
	return publicationcap.New(owner, p.ingress.peer.ProfileId).FindPublication(context.Background(), capabilityport.FindPublicationParams{
		Facts: &publication.Facts{Snapshot: []byte("{}")},
		Grant: publishedGrant(grant),
	})
}

func (p *taskPublicationFixture) sourceFacts(t *testing.T, metadata *sourcepeer.CodexSource) *peerport.DocumentFacts {
	t.Helper()
	p.ingress.taskCurrentSource = fixtureTaskSource{sourceAnswer(metadata)}
	return &peerport.DocumentFacts{Snapshot: []byte("{}")}
}

func (p *taskPublicationFixture) publish(t *testing.T, m *sourcepeer.CodexSource) *wire.ComputerAuthorityPublication {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.ingress.Publish(context.Background(), fmt.Sprintf("publish-%d", p.sequence), publishing{
		withdrawn:        *d,
		SettingsRevision: fmt.Sprint(p.sequence),
		Approval:         p.grant,
		Facts:            p.sourceFacts(t, m),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// requireFreeIDs proves by admission that nothing consumed taskID or turnID. It
// republishes and admits, so ask it last. A root that is unknown or out of
// fences admits nothing by design, so there is nothing to ask of it.
func (p *taskPublicationFixture) requireFreeIDs(t *testing.T, taskID, turnID string) {
	t.Helper()
	if p.ingress.revoked() || p.ingress.rootState().Exhausted() {
		return
	}
	// Admission reads the real clock, which a fixture's approval may be behind,
	// and the Store its own: give both the present.
	p.store.clock.now = time.UnixMilli(time.Now().UnixMilli()).UTC()
	p.grant.ExpiresAt = p.store.clock.now.Add(time.Hour)
	in := readIntentAdmission{
		Publication:  *p.publish(t, nil),
		SessionId:    "session",
		TaskId:       taskID,
		TurnId:       turnID,
		WorkspaceIds: []string{p.grant.Workspaces[0].WorkspaceID},
	}
	if out, err := p.ingress.Admit(context.Background(), "probe-free-ids", in); err != nil || out == nil {
		t.Fatal("Task and Turn IDs were not left free", out, err)
	}
}

func (p *taskPublicationFixture) read() (codexclient.AuthoritySnapshot, error) {
	return p.ingress.currentCodexAuthority(context.Background(), p.input.HostID, p.input.ScratchRoot)
}

type taskPublicationVerifier struct {
	delegate codexclient.SelectionVerifier
	armed    atomic.Bool
	entered  chan struct{}
	release  chan struct{}
}

func (v *taskPublicationVerifier) Verify(ctx context.Context, s codexclient.Selection) error {
	if v.armed.Swap(false) {
		close(v.entered)
		select {
		case <-v.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return v.delegate.Verify(ctx, s)
}

func TestTaskPublicationIsCurrentBeforeAndAfterActualComputerAdmission(t *testing.T) {
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, &p.metadata)
	before, err := p.read()
	if err != nil || p.ingress.rootState().Active() {
		t.Fatal(err)
	}
	_, err = p.ingress.Admit(context.Background(), "admit-computer", readIntentAdmission{
		Publication:  *receipt,
		SessionId:    "second-session",
		TaskId:       "second-task",
		TurnId:       "second-turn",
		WorkspaceIds: []string{p.metadata.WorkspaceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := p.read()
	if err != nil || before != after || !p.ingress.rootState().Active() || p.store.revision != 3 {
		t.Fatal("Computer store/admission counters invalidated identical Task grant", p.store.revision, err)
	}
}

func TestTaskPublicationRejectsMissingChangedRestrictedAndUnknownSource(t *testing.T) {
	for _, mode := range []string{"missing", "changed", "unknown", "restricted", "crossed", "same-fence"} {
		t.Run(mode, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			receipt := p.publish(t, &p.metadata)
			before, err := p.read()
			if err != nil {
				t.Fatal(err)
			}
			a, err := codexclient.NewSelectionAuthority(codexclient.SelectionAuthorityOptions{
				Selected:    before,
				ReadCurrent: func(context.Context) (codexclient.AuthoritySnapshot, error) { return p.read() },
				Verifier:    p.f.task.Pipe,
				Now:         p.input.Now,
			})
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				p.publish(t, nil)
			case "changed":
				m := p.metadata
				m.Model = "changed-model"
				p.publish(t, &m)
			case "unknown":
				p.ingress.poison()
			case "restricted":
				p.grant.ExcludedPaths = []authority.Exclusion{{
					WorkspaceID:       p.metadata.WorkspaceID,
					Path:              p.metadata.Writer.Path + "/secret",
					RestrictionSource: authority.ComputerApprovalSource,
				}}
				d, e := p.ingress.Deactivate(context.Background(), "restricted-withdraw")
				if e != nil {
					t.Fatal(e)
				}
				_, e = p.ingress.Publish(context.Background(), "restricted-publish", publishing{
					withdrawn:        *d,
					SettingsRevision: "2",
					Approval:         p.grant,
					Facts:            p.sourceFacts(t, &p.metadata),
				})
				if e == nil || p.store.updates != 1 {
					t.Fatal("unsupported restriction published", e)
				}
			case "crossed":
				if _, err := p.ingress.rootState().Withdraw(); err != nil {
					t.Error(err)
				}
			case "same-fence":
				_, e := p.ingress.Publish(context.Background(), "second-publish", publishing{
					withdrawn: withdrawn{
						Fence:         receipt.Fence,
						StoreRevision: receipt.StoreRevision,
					},
					SettingsRevision: "2",
					Approval:         p.grant,
					Facts:            p.sourceFacts(t, &p.metadata),
				})
				if e == nil || p.store.updates != 1 {
					t.Fatal("same fence republished", e)
				}
				return
			}
			if e := a.Recheck(context.Background(), before.Selection.Binding); e == nil {
				t.Fatal("old source revived")
			}
			if p.f.task.Pipe.Launches.Load() != 0 {
				t.Fatal("validation launched provider")
			}
		})
	}
}

func TestTaskPublicationCopiesCallerMetadataAndPoisonsUnknownCommit(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	before, err := p.read()
	if err != nil {
		t.Fatal(err)
	}
	*p.metadata.Effort = "different"
	p.metadata.Followup.SchemaSHA256 = strings.Repeat("f", 64)
	after, err := p.read()
	if err != nil || before != after {
		t.Fatal("caller mutated retained source", err)
	}
	p.store.unknown = true
	d, err := p.ingress.Deactivate(context.Background(), "unknown-withdraw")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.ingress.Publish(context.Background(), "unknown-publish", publishing{
		withdrawn:        *d,
		SettingsRevision: "2",
		Approval:         p.grant,
		Facts:            p.sourceFacts(t, &p.metadata),
	})
	if err == nil {
		t.Fatal("controlled lost storage ACK accepted")
	}
	if _, err = p.read(); !errors.Is(err, taskdomain.ErrUnknown) {
		t.Fatal("unknown publication restored current authority", err)
	}
}

// Path-bound approval: a reboot renumbers the volume, so the approval's saved
// pair goes stale while the published writer tuple is the live witness frozen
// at route setup. Publication joins by ID, path, access and Git metadata and
// keeps the published witness for native dispatch verification.
func TestTaskPublicationAcceptsStaleSavedPairAndKeepsLiveWriterWitness(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.grant.Workspaces[0].RootIdentity = authority.RootIdentity{
		Device: "16777231",
		Inode:  "1",
	}
	p.publish(t, &p.metadata)
	got, err := p.read()
	if err != nil {
		t.Fatal("stale saved pair refused publication", err)
	}
	if got.Selection.Binding.Writer.Device != p.metadata.Writer.Device || got.Selection.Binding.Writer.Inode != p.metadata.Writer.Inode {
		t.Fatal("published live writer witness replaced")
	}
}

// parkedPublication parks the next Publish inside its Store write.
func parkedPublication(p *taskPublicationFixture) *retirementPublicationStore {
	store := &retirementPublicationStore{
		taskPublicationStore: p.store,
		entered:              make(chan struct{}),
		release:              make(chan struct{}),
	}
	p.ingress.store = store
	return store
}

// A Publish refuses a stale or active fence and a republished fence before it
// claims or writes. A known publication claims once, writes once, leaves the
// fence withdrawn and returns the exact receipt it retains: the next Store
// revision and the SHA-256 of the JSON of the approval it published. A reused
// operation ID refuses at the claim, after the fence checks, without a write.
func TestRootPublicationReceiptAndRefusalsBeforeTheClaim(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	d, err := p.ingress.Deactivate(ctx, "withdraw-receipt")
	if err != nil || d.Fence != "2" || d.StoreRevision != "1" {
		t.Fatal("withdrawal", d, err)
	}
	request := func(fence string) publishing {
		return publishing{
			withdrawn: withdrawn{
				Fence:         fence,
				StoreRevision: d.StoreRevision,
			},
			SettingsRevision: "5",
			Approval:         p.grant,
			Renewable:        true,
		}
	}
	refusedBeforeClaim := func(what string, operation string, in publishing) {
		t.Helper()
		claims, updates := operationClaims(p.ingress), p.store.updates
		out, err := p.ingress.Publish(ctx, operation, in)
		if out != nil || !reflect.DeepEqual(err, workspace.Unavailable()) || operationClaims(p.ingress) != claims || p.store.updates != updates {
			t.Fatal(what, out, err)
		}
	}
	refusedBeforeClaim("stale fence", "publish-stale", request("1"))
	// An active fence refuses too, on a root of its own: only a further
	// withdrawal ends its admission, and that moves the fence.
	active := newTaskPublicationFixture(t)
	w, err := active.ingress.Deactivate(ctx, "withdraw-active")
	if err != nil || w.Fence != d.Fence {
		t.Fatal("withdrawal", w, err)
	}
	if err := active.ingress.rootState().Activate(active.ingress.rootState().Revision()); err != nil {
		t.Fatal(err)
	}
	activeClaims := operationClaims(active.ingress)
	if out, err := active.ingress.Publish(ctx, "publish-active", publishing{
		withdrawn:        *w,
		SettingsRevision: "5",
		Approval:         active.grant,
		Renewable:        true,
	}); out != nil ||
		!reflect.DeepEqual(err, workspace.Unavailable()) || operationClaims(active.ingress) != activeClaims || active.store.updates != 0 {
		t.Fatal("active fence", out, err)
	}
	claims := operationClaims(p.ingress)
	out, err := p.ingress.Publish(ctx, "publish-receipt", request(d.Fence))
	if err != nil || out == nil {
		t.Fatal("publication", err)
	}
	published := p.ingress.known()
	raw, err := json.Marshal(published.Approval)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	want := wire.ComputerAuthorityPublication{
		Fence:              "2",
		StoreRevision:      "2",
		SettingsRevision:   "5",
		Generation:         "7",
		ApprovalDigest:     hex.EncodeToString(digest[:]),
		PublishOperationId: "publish-receipt",
	}
	if *out != want || p.ingress.receipt() != want || !published.Renewable || published.Current != nil || published.RefreshCount != 0 ||
		publicationpeer.Selected(published.Carried()) != (taskSelection{}) || operationClaims(p.ingress) != claims+1 || p.store.updates != 1 ||
		!p.ingress.rootState().Inactive(2) || p.ingress.rootState().Unknown() {
		t.Fatalf("receipt or retained publication: %+v %+v", *out, p.ingress.receipt())
	}
	refusedBeforeClaim("republished fence", "publish-again", request(d.Fence))
	next, err := p.ingress.Deactivate(ctx, "withdraw-reuse")
	if err != nil {
		t.Fatal(err)
	}
	claims = operationClaims(p.ingress)
	in := request(next.Fence)
	in.StoreRevision = next.StoreRevision
	if out, err := p.ingress.Publish(ctx, "publish-receipt", in); out != nil || !reflect.DeepEqual(err, workspace.Unavailable()) ||
		operationClaims(p.ingress) != claims || p.store.updates != 1 || !reflect.DeepEqual(p.ingress.known(), published) {
		t.Fatal("reused publication ID", out, err)
	}
}

// Deactivate never waits for the effects gate. A withdrawal that crosses a
// Publish inside its Store write claims, advances the fence and returns at
// once. The Publish then finds its fence moved after a known commit: it
// returns COMPUTER_PUBLICATION_UNKNOWN and marks the root unknown without a
// second fence step, and installs no publication. Every later claim refuses.
func TestRootPublicationDeactivateCrossingTheStoreWriteIsUnknown(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	d, err := p.ingress.Deactivate(ctx, "withdraw-before")
	if err != nil {
		t.Fatal(err)
	}
	store := parkedPublication(p)
	published := make(chan error, 1)
	go func() {
		out, err := p.ingress.Publish(ctx, "publish-crossed", publishing{
			withdrawn:        *d,
			SettingsRevision: "1",
			Approval:         p.grant,
		})
		if out != nil {
			err = errors.Join(err, errors.New("crossed publication returned a receipt"))
		}
		published <- err
	}()
	<-store.entered
	crossed, err := p.ingress.Deactivate(ctx, "withdraw-crossing")
	if err != nil || crossed.Fence != "3" {
		close(store.release)
		<-published
		t.Fatal("withdrawal waited for or refused beside an in-flight publication", crossed, err)
	}
	close(store.release)
	err = <-published
	if err == nil || err.Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal("crossed publication", err)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.known() != nil || p.ingress.rootState().Revision() != 3 || p.ingress.rootState().Active() || p.store.updates != 1 {
		t.Fatal("crossed publication state", p.ingress.rootState().Unknown(), p.ingress.known(), p.ingress.rootState().Revision())
	}
	if out, err := p.ingress.Deactivate(ctx, "withdraw-after"); out != nil || err == nil || p.ingress.rootState().Revision() != 3 {
		t.Fatal("unknown root admitted a withdrawal", out, err)
	}
}

// An unknown Store commit poisons the root: the fence is withdrawn exactly
// once more, the root is unknown, and the earlier publication stays the
// retained one. From then on every claiming entry refuses before its effect
// and every read of the publication refuses, all without a claim.
func TestRootPublicationPoisonAfterUnknownCommit(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	p.publish(t, nil)
	retained := p.ingress.known()
	p.store.unknown = true
	d, err := p.ingress.Deactivate(ctx, "withdraw-unknown")
	if err != nil || d.Fence != "3" {
		t.Fatal(err)
	}
	out, err := p.ingress.Publish(ctx, "publish-unknown", publishing{
		withdrawn:        *d,
		SettingsRevision: "2",
		Approval:         p.grant,
	})
	if out != nil || !accessrepo.OutcomeUnknown(err) {
		t.Fatal("unknown commit", out, err)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.rootState().Revision() != 4 || p.ingress.rootState().Active() || !reflect.DeepEqual(p.ingress.known(), retained) || p.store.updates != 2 {
		t.Fatal("poison state", p.ingress.rootState().Unknown(), p.ingress.rootState().Revision(), p.ingress.known())
	}
	claims := operationClaims(p.ingress)
	if out, err := p.ingress.Deactivate(ctx, "withdraw-poisoned"); out != nil || err == nil || p.ingress.rootState().Revision() != 4 {
		t.Fatal("poisoned withdrawal", out, err)
	}
	if out, err := p.ingress.Publish(ctx, "publish-poisoned", publishing{
		withdrawn: withdrawn{
			Fence:         "4",
			StoreRevision: "3",
		},
		SettingsRevision: "3",
		Approval:         p.grant,
	}); out != nil || err == nil || p.store.updates != 2 {
		t.Fatal("poisoned publication wrote", out, err)
	}
	if route, err := p.ingress.route.Selected(); route != nil || err == nil {
		t.Fatal("poisoned route selected")
	}
	if err := p.ingress.root.Refresh(ctx); err == nil {
		t.Fatal("poisoned renewal currentness")
	}
	if _, err := p.read(); !errors.Is(err, taskdomain.ErrUnknown) {
		t.Fatal("poisoned Task source", err)
	}
	if operationClaims(p.ingress) != claims {
		t.Fatal("a refusal after poison claimed")
	}
}

// Publish and a read-intent admission share the effects gate. An admission that
// arrives while a Publish is inside its Store write waits for it, then sees
// the new publication and refuses the old receipt before its claim. The new
// receipt admits.
func TestRootPublicationSerializesAdmitBehindPublish(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	old := p.publish(t, nil)
	d, err := p.ingress.Deactivate(ctx, "withdraw-serialized")
	if err != nil {
		t.Fatal(err)
	}
	store := parkedPublication(p)
	published := make(chan *wire.ComputerAuthorityPublication, 1)
	go func() {
		out, _ := p.ingress.Publish(ctx, "publish-serialized", publishing{
			withdrawn:        *d,
			SettingsRevision: "2",
			Approval:         p.grant,
		})
		published <- out
	}()
	<-store.entered
	admit := func(operation, turn string, receipt wire.ComputerAuthorityPublication) (*intent.Receipt, error) {
		return p.ingress.Admit(ctx, operation, readIntentAdmission{
			Publication:  receipt,
			SessionId:    "session-" + turn,
			TaskId:       "task-" + turn,
			TurnId:       turn,
			WorkspaceIds: []string{p.metadata.WorkspaceID},
		})
	}
	type admitted struct {
		out *intent.Receipt
		err error
	}
	waiting := make(chan admitted, 1)
	go func() { out, err := admit("admit-old", "old-turn", *old); waiting <- admitted{out, err} }()
	select {
	case got := <-waiting:
		close(store.release)
		<-published
		t.Fatal("admission crossed an in-flight publication", got.out, got.err)
	case <-time.After(20 * time.Millisecond):
	}
	close(store.release)
	current := <-published
	got := <-waiting
	var refused *computerdomain.WorkspaceFailure
	if current == nil || got.out != nil || failure.Of(got.err) != failure.Refused || !errors.As(got.err, &refused) || !reflect.DeepEqual(error(refused), workspace.Unavailable()) || operationClaimed(p.ingress, "admit-old") || p.ingress.rootState().Active() {
		t.Fatal("old receipt after the publication", current, got.out, got.err)
	}
	if out, err := admit("admit-current", "current-turn", *current); err != nil || out == nil || !p.ingress.rootState().Active() {
		t.Fatal("current receipt", out, err)
	}
}

// The settings document's withdrawal never crosses an admission that has
// claimed: it waits after the claim and while Chat writes, and both succeed. An
// admission that has not claimed yet is refused, having changed nothing. The
// next publication admits again.
func TestRootAdmissionIsNotCrossedByTheDocumentsWithdrawal(t *testing.T) {
	ctx := context.Background()
	for name, arrange := range map[string]func(*taskPublicationFixture, func()){
		"store status": func(p *taskPublicationFixture, withdraw func()) { p.store.onStatus = withdraw },
		"claim": func(p *taskPublicationFixture, withdraw func()) {
			probe := probeRootClaims(t, p.ingress)
			probe.claimed = withdraw
		},
		"chat": func(p *taskPublicationFixture, withdraw func()) { p.f.chat.records.hook = withdraw },
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			admit := func(turn string, receipt wire.ComputerAuthorityPublication) (*intent.Receipt, error) {
				return p.ingress.Admit(ctx, "admit-"+turn, readIntentAdmission{
					Publication:  receipt,
					SessionId:    "session-" + turn,
					TaskId:       "task-" + turn,
					TurnId:       turn,
					WorkspaceIds: []string{p.metadata.WorkspaceID},
				})
			}
			receipt := p.publish(t, nil)
			done := make(chan error, 1)
			arrange(p, func() {
				go func() {
					_, _, err := p.ingress.root.DeactivateAfterAdmission(ctx, "document-change")
					done <- err
				}()
				select {
				case err := <-done:
					t.Error("withdrawn across the admission", err)
					done <- err
				case <-time.After(30 * time.Millisecond):
				}
			})
			out, err := admit("crossed", *receipt)
			if name == "store status" {
				var refused *failure.Error
				if !errors.As(err, &refused) || refused.Code() != "COMPUTER_ADMISSION_REFUSED" {
					t.Fatal("admission before its claim", out, err)
				}
			} else if err != nil || out == nil {
				t.Fatal("admission", out, err)
			}
			if err := <-done; err != nil || p.ingress.rootState().Active() || p.ingress.rootState().Unknown() {
				t.Fatal("withdrawal after the admission", err)
			}
			if out, err := admit("fresh", *p.publish(t, nil)); err != nil || out == nil {
				t.Fatal("admission after the withdrawal", out, err)
			}
		})
	}
}

func TestWithdrawalBarsAnAdmissionBetweenCheckAndClaim(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	probe := probeRootClaims(t, p.ingress)
	in := readIntentAdmission{
		Publication:  *p.publish(t, nil),
		SessionId:    "session",
		TaskId:       "task",
		TurnId:       "turn",
		WorkspaceIds: []string{p.metadata.WorkspaceID},
	}
	entries := len(p.f.chat.records.entries)
	var done <-chan error
	probe.before = func() { done = pendingWithdrawal(t, p.ingress) }
	out, err := p.ingress.Admit(ctx, "pending", in)
	if done == nil {
		t.Fatal("admission did not reach the claim")
	}
	if withdrawal := <-done; withdrawal != nil || !operationClaimed(p.ingress, "document-change") {
		t.Fatal("document withdrawal", withdrawal)
	}
	if out != nil || failure.Of(err) != failure.Refused {
		t.Fatal("barred admission", out, err)
	}
	if len(p.f.chat.records.entries) != entries || p.store.admits != 0 {
		t.Fatal("barred admission wrote a journal", len(p.f.chat.records.entries)-entries, p.store.admits)
	}
	// The barred admission claimed nothing: a fresh publication admits its ID.
	in.Publication = *p.publish(t, nil)
	if out, err := p.ingress.Admit(ctx, "pending", in); err != nil || out == nil {
		t.Fatal("fresh admission", out, err)
	}
}

// The caller holds effects. Wait for the bar itself, not a scheduling delay.
func pendingWithdrawal(t *testing.T, root *ComputerIngress) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, _, err := root.root.DeactivateAfterAdmission(context.Background(), "document-change")
		done <- err
	}()
	for deadline := time.Now().Add(time.Second); !root.root.Withdrawing(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("withdrawal never barred the fence")
			break
		}
	}
	return done
}

func TestWithdrawalRefusesConnectorOpenBeforeRefresh(t *testing.T) {
	f := newTaskReadSourceFixture(t)
	p := f.publication
	s := readConnector(t, f, &connectorEndpointFixture{})
	t.Cleanup(func() { _ = s.Shutdown() })
	ctx := context.Background()
	in := wire.ComputerConnectorOpen{
		Publication:         p.ingress.receipt(),
		RuntimeId:           "runtime",
		ConnectorGeneration: "1",
		LaunchDigest:        strings.Repeat("b", 64),
	}
	// Refresh needs effects. A refused preflight must finish while we hold it.
	p.ingress.effects.Lock()
	done := pendingWithdrawal(t, p.ingress)
	opened := make(chan error, 1)
	go func() {
		_, err := s.Open(ctx, "pending-open", in)
		opened <- err
	}()
	select {
	case err := <-opened:
		p.ingress.effects.Unlock()
		if err == nil || !operationClaimed(p.ingress, "pending-open") {
			t.Error("expected refusal after the Open claim", err)
		}
	case <-time.After(time.Second):
		p.ingress.effects.Unlock()
		t.Error("Open waited for refresh during withdrawal", <-opened)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	in.Publication = *p.publish(t, nil)
	if out, err := s.Open(ctx, "fresh-open", in); err != nil || out == nil {
		t.Fatal("fresh Open", out, err)
	}
}

// rootClaimSite is which root locks the caller held when a claim began.
type rootClaimSite struct {
	effects    bool
	fence      bool
	projection bool
}

// rootClaimProbe is the root's claim gate with a witness, as P7's ledger
// probe: each claim records the root locks its caller holds, then takes the
// root state lock as the claim set's one gate.
type rootClaimProbe struct {
	root   *ComputerIngress
	sites  []rootClaimSite // guarded by root.mu
	before func()
	// claimed runs once, just after the next claim.
	claimed func()
}

func (g *rootClaimProbe) Lock() {
	if hook := g.before; hook != nil {
		g.before = nil
		hook()
	}
	site := rootClaimSite{
		effects:    mutexHeld(&g.root.effects),
		fence:      mutexHeld(&g.root.guard.mu),
		projection: writeHeld(&g.root.approvalProjection),
	}
	g.root.mu.Lock()
	g.sites = append(g.sites, site)
}

func (g *rootClaimProbe) Unlock() {
	hook := g.claimed
	g.claimed = nil
	g.root.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func probeRootClaims(t *testing.T, root *ComputerIngress) *rootClaimProbe {
	t.Helper()
	probe := &rootClaimProbe{root: root}
	claims, err := claimcap.New(claimcap.Deps{
		Gate:        probe,
		Revoked:     root.revoked,
		Valid:       envelope.ValidID,
		Unavailable: workspace.Unavailable,
	})
	if err != nil {
		t.Fatal(err)
	}
	root.mu.Lock()
	root.operations = claims
	root.mu.Unlock()
	return probe
}

func (g *rootClaimProbe) take() []rootClaimSite {
	g.root.mu.Lock()
	defer g.root.mu.Unlock()
	sites := g.sites
	g.sites = nil
	return sites
}

// A withdrawal that lands after the Store inserted the participant crosses
// the admission's commit boundary. The admission is unknown: no receipt, no
// installed route and no usable captured admission. The root stays unknown,
// the fence moved exactly the one withdrawal step, and no replacement claim
// succeeds.
func TestRootAdmissionCrossedAfterTheParticipantIsUnknown(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, nil)
	fence, err := strconv.ParseUint(receipt.Fence, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	withdrawals := 0
	p.store.afterAdmit = func() {
		withdrawals++
		if _, err := p.ingress.rootState().Withdraw(); err != nil {
			t.Error(err)
		}
	}
	request := func(turn string) readIntentAdmission {
		return readIntentAdmission{
			Publication:  *receipt,
			SessionId:    "session-" + turn,
			TaskId:       "task-" + turn,
			TurnId:       turn,
			WorkspaceIds: []string{p.metadata.WorkspaceID},
		}
	}
	out, err := p.ingress.Admit(ctx, "admit-crossed", request("crossed"))
	if err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || out != nil || withdrawals != 1 || p.store.admits != 1 {
		t.Fatal("crossed admission", out, err, withdrawals, p.store.admits)
	}
	if selected, err := p.ingress.route.Selected(); err == nil || selected != nil {
		t.Fatal("unknown root selected a route", selected)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.rootState().Active() || p.ingress.rootState().Exhausted() || p.ingress.rootState().Revision() != fence+1 {
		t.Fatal("fence after the crossed admission", p.ingress.rootState().Revision(), fence)
	}
	p.store.afterAdmit = nil
	if out, err := p.ingress.Admit(ctx, "admit-replacement", request("replacement")); err == nil || out != nil {
		t.Fatal("replacement admission", out, err)
	}
	if out, err := p.ingress.Deactivate(ctx, "withdraw-replacement"); err == nil || out != nil || slices.Contains(p.ingress.claimLog.all(), "withdraw-replacement") {
		t.Fatal("replacement withdrawal", out, err)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.rootState().Revision() != fence+1 || p.store.admits != 1 {
		t.Fatal("root left unknown", p.ingress.rootState().Revision(), p.store.admits)
	}
}

// publishOnce withdraws and publishes one request on the fixture's root.
func (p *taskPublicationFixture) publishOnce(t *testing.T, operation string, edit func(*publishing)) (*wire.ComputerAuthorityPublication, error) {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("once-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	request := publishing{
		withdrawn:        *d,
		SettingsRevision: fmt.Sprint(p.sequence),
		Approval:         p.grant,
	}
	if edit != nil {
		edit(&request)
	}
	return p.ingress.Publish(context.Background(), operation, request)
}

// The receipt is a wire value hosts compare byte for byte, and its digest is
// taken over the published approval's JSON encoding: absent collections,
// non-ASCII text, line separators and HTML-escaped characters included.
func TestPublicationReceiptIsByteStable(t *testing.T) {
	full := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{
			{
				WorkspaceID: "work",
				Root:        "/fixture/<a&b>/über-\u2028\u2029-日本",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "2",
				},
				GitMetadata: &authority.GitMetadata{
					GitDirectory:    "/fixture/<g>&/.git",
					CommonDirectory: "/fixture/.git",
				},
				GitHistoryApproved: true,
				ShellVerified:      true,
			},
			{
				WorkspaceID: "second",
				Root:        "/fixture/second",
				Access:      authority.ReadAccess,
				RootIdentity: authority.RootIdentity{
					Device: "3",
					Inode:  "4",
				},
			}},
		ExcludedPaths: []authority.Exclusion{{
			WorkspaceID:       "work",
			Path:              `тайна/<secret>&"q".txt`,
			RestrictionSource: authority.ComputerApprovalSource,
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		FilePolicy:   authority.RootScopedFiles,
		ExpiresAt:    time.UnixMilli(1900000000123).UTC(),
	}
	empty := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 7,
		Network:    authority.NoNetwork,
		Commands:   authority.NoCommands,
		ExpiresAt:  time.UnixMilli(1900000000000).UTC(),
	}
	for name, tc := range map[string]struct {
		grant  authority.Approval
		digest string
	}{
		"full":  {full, "af62274c18dafcd570a173b42470450fe586af291c25f19e5a8808c9c54d39be"},
		"empty": {empty, "5497b4cd20a2ad4825f205f31c05ff757cb66edfd3224675a931726b31d2ae11"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			p.grant = tc.grant
			revision := p.store.revision
			receipt, err := p.publishOnce(t, "golden", nil)
			if err != nil {
				t.Fatal(err)
			}
			want := wire.ComputerAuthorityPublication{
				Fence:              "2",
				StoreRevision:      fmt.Sprint(revision + 1),
				SettingsRevision:   "1",
				Generation:         "7",
				ApprovalDigest:     tc.digest,
				PublishOperationId: "golden",
			}
			if *receipt != want {
				t.Fatalf("receipt %+v, want %+v", *receipt, want)
			}
		})
	}
}

// Each preparation refusal keeps its own error, in the original order, and
// reaches neither the claim set nor the Store.
func TestPublicationRefusesAtEachPreparationStep(t *testing.T) {
	for name, tc := range map[string]struct {
		edit     func(*testing.T, *taskPublicationFixture, *publishing)
		want     error
		resolved bool
	}{
		"task source": {
			edit: func(t *testing.T, p *taskPublicationFixture, r *publishing) {
				r.Facts = p.sourceFacts(t, &p.metadata)
				r.Facts.NowMillis = 9007199254740992
			},
			want: taskdomain.ErrUnavailable,
		},
		"codex selection": {
			edit: func(t *testing.T, p *taskPublicationFixture, r *publishing) {
				metadata := p.metadata
				metadata.VerifiedWorkspaceID = "other"
				r.Facts = p.sourceFacts(t, &metadata)
			},
			want:     taskdomain.ErrUnavailable,
			resolved: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			resolved := false
			var updates, claims int
			_, err := p.publishOnce(t, "refused", func(r *publishing) {
				tc.edit(t, p, r)
				if resolver := p.ingress.taskCurrentSource; resolver != nil {
					p.ingress.taskCurrentSource = sourceResolverFunc(func(ctx context.Context, in sourcepeer.Request) (*sourcepeer.Response, error) {
						resolved = true
						return resolver.Resolve(ctx, in)
					})
				}
				updates, claims = p.store.updates, operationClaims(p.ingress)
			})
			switch {
			case err == nil, resolved != tc.resolved:
				t.Fatal(err, resolved)
			case !errors.Is(err, tc.want):
				t.Fatal(err)
			}
			if p.store.updates != updates || operationClaims(p.ingress) != claims || operationClaimed(p.ingress, "refused") {
				t.Fatal("a preparation refusal reached the claim or the Store")
			}
		})
	}
}

// publishedJoin is the one call the join pins below make, so their expectations
// stay fixed when the join changes its owner.
func publishedJoin(p *taskPublicationFixture, m *sourcepeer.CodexSource, grant authority.Approval) (*codexclient.AuthoritySnapshot, error) {
	joined, err := derivedPublication(p, m, grant)
	return codexclient.Published(joined), err
}

func copyPublished(m sourcepeer.CodexSource) sourcepeer.CodexSource {
	effort, followup := *m.Effort, *m.Followup
	m.Effort, m.Followup = &effort, &followup
	return m
}

func TestTaskPublicationJoinMapsEveryFieldIntoTheSnapshot(t *testing.T) {
	p := newTaskPublicationFixture(t)
	m := copyPublished(p.metadata)
	grant := p.grant.Clone()
	granted, err := time.Parse(time.RFC3339Nano, m.GrantedAt)
	if err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339Nano, m.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	selection := codexclient.Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:    task.Codex,
			ProfileID:   p.ingress.peer.ProfileId,
			ProjectID:   m.ProjectID,
			WorkspaceID: m.WorkspaceID,
			Project: task.Root{
				Path:               m.Project.Path,
				Device:             m.Project.Device,
				Inode:              m.Project.Inode,
				GitCommonDirectory: m.Project.GitCommonDirectory,
			},
			Writer: task.Root{
				Path:               m.Writer.Path,
				Device:             m.Writer.Device,
				Inode:              m.Writer.Inode,
				GitCommonDirectory: m.Writer.GitCommonDirectory,
			},
			ModelAlias:   m.ModelAlias,
			Model:        m.Model,
			Effort:       *m.Effort,
			ConfigDigest: m.ConfigDigest,
		},
		ExecutablePath:    m.ExecutablePath,
		ExecutableSHA256:  m.ExecutableSHA256,
		SocketPath:        m.SocketPath,
		ExpectedCodexHome: m.ExpectedCodexHome,
		Protocol:          m.Protocol,
		SchemaSHA256:      m.HandoffSchemaSHA256,
		Sandbox:           m.Sandbox,
		ApprovalPolicy:    m.ApprovalPolicy,
		GrantedAt:         granted.UTC(),
		ExpiresAt:         expires.UTC(),
	}
	want := codexclient.AuthoritySnapshot{
		State:                      codexclient.AuthorityReady,
		Selection:                  selection,
		HostGeneration:             3,
		ComputerGeneration:         7,
		GrantHostGeneration:        3,
		GrantComputerGeneration:    7,
		Approved:                   true,
		Access:                     codexclient.WorkspaceWrite,
		VerifiedWorkspaceID:        m.VerifiedWorkspaceID,
		VerifiedComputerGeneration: 7,
		Handoff: codexclient.HandoffQualification{
			ExecutablePath:           m.ExecutablePath,
			ExecutableSHA256:         m.ExecutableSHA256,
			Protocol:                 m.Protocol,
			SchemaSHA256:             m.HandoffSchemaSHA256,
			HostGeneration:           3,
			ProjectBoundCreateStatus: true,
		},
		Followup: codexclient.FollowupQualification{
			Selection: selection,
			Witness: codexclient.FollowupSchemaWitness{
				Kind:             m.Followup.Kind,
				Protocol:         m.Followup.Protocol,
				BaseSchemaSHA256: m.Followup.BaseSchemaSHA256,
				SchemaSHA256:     m.Followup.SchemaSHA256,
			},
		},
	}
	got, err := publishedJoin(p, &m, grant)
	if err != nil || got == nil || *got != want {
		t.Fatalf("joined snapshot = %+v, %v; want %+v", got, err, want)
	}
	m.Effort, m.Followup = nil, nil
	want.Selection.Binding.Effort, want.Followup = "", codexclient.FollowupQualification{}
	if got, err = publishedJoin(p, &m, grant); err != nil || got == nil || *got != want {
		t.Fatalf("absent effort and follow-up = %+v, %v; want %+v", got, err, want)
	}
	if got, err = publishedJoin(p, nil, authority.Approval{}); err != nil || got != nil {
		t.Fatal("absent source was not an absent selection", got, err)
	}
}

func TestTaskPublicationJoinRefusesEachBrokenFact(t *testing.T) {
	type edit = func(*sourcepeer.CodexSource, *authority.Approval)
	src := func(f func(*sourcepeer.CodexSource)) edit {
		return func(m *sourcepeer.CodexSource, _ *authority.Approval) { f(m) }
	}
	approved := func(f func(*authority.Approval)) edit {
		return func(_ *sourcepeer.CodexSource, a *authority.Approval) { f(a) }
	}
	instant := func(x time.Time) string { return x.Format(time.RFC3339Nano) }
	granted := func(m *sourcepeer.CodexSource) time.Time {
		x, _ := time.Parse(time.RFC3339Nano, m.GrantedAt)
		return x
	}
	cases := map[string]edit{
		"invalid wire value":     src(func(m *sourcepeer.CodexSource) { m.ProjectID = "" }),
		"unbound create status":  src(func(m *sourcepeer.CodexSource) { m.ProjectBoundCreateStatus = false }),
		"base is handoff schema": src(func(m *sourcepeer.CodexSource) { m.BaseSchemaSHA256 = m.HandoffSchemaSHA256 }),
		"zero host generation":   src(func(m *sourcepeer.CodexSource) { m.HostGeneration, m.GrantHostGeneration = "0", "0" }),
		"unsafe host generation": src(func(m *sourcepeer.CodexSource) {
			m.HostGeneration, m.GrantHostGeneration = "9007199254740992", "9007199254740992"
		}),
		"text host generation":   src(func(m *sourcepeer.CodexSource) { m.HostGeneration, m.GrantHostGeneration = "x", "x" }),
		"crossed host grant":     src(func(m *sourcepeer.CodexSource) { m.GrantHostGeneration = "4" }),
		"crossed computer grant": src(func(m *sourcepeer.CodexSource) { m.GrantComputerGeneration = "8" }),
		"crossed verified":       src(func(m *sourcepeer.CodexSource) { m.VerifiedComputerGeneration = "8" }),
		"crossed approval":       approved(func(a *authority.Approval) { a.Generation = 8 }),
		"unverified workspace":   src(func(m *sourcepeer.CodexSource) { m.VerifiedWorkspaceID = "other" }),
		"crossed git directory":  src(func(m *sourcepeer.CodexSource) { m.Project.GitCommonDirectory = "/other/.git" }),
		"relative project":       src(func(m *sourcepeer.CodexSource) { m.Project.Path = "relative" }),
		"root executable":        src(func(m *sourcepeer.CodexSource) { m.ExecutablePath = "/" }),
		"unclean socket":         src(func(m *sourcepeer.CodexSource) { m.SocketPath = "/a/../socket" }),
		"trailing home":          src(func(m *sourcepeer.CodexSource) { m.ExpectedCodexHome += "/" }),
		"empty home segment":     src(func(m *sourcepeer.CodexSource) { m.ExpectedCodexHome = "/a//home" }),
		"dot socket segment":     src(func(m *sourcepeer.CodexSource) { m.SocketPath = "/a/./socket" }),
		"nul socket":             src(func(m *sourcepeer.CodexSource) { m.SocketPath = "/a\x00b" }),
		"long socket":            src(func(m *sourcepeer.CodexSource) { m.SocketPath = "/" + strings.Repeat("a", 4096) }),
		"unparsed grant":         src(func(m *sourcepeer.CodexSource) { m.GrantedAt = "yesterday" }),
		"unparsed expiry":        src(func(m *sourcepeer.CodexSource) { m.ExpiresAt = "tomorrow" }),
		"sub-millisecond grant":  src(func(m *sourcepeer.CodexSource) { m.GrantedAt = instant(granted(m).Add(time.Microsecond)) }),
		"sub-millisecond expiry": src(func(m *sourcepeer.CodexSource) { m.ExpiresAt = instant(granted(m).Add(time.Hour + time.Microsecond)) }),
		"expiry at grant":        src(func(m *sourcepeer.CodexSource) { m.ExpiresAt = m.GrantedAt }),
		"grant beyond twelve hours": func(m *sourcepeer.CodexSource, a *authority.Approval) {
			m.ExpiresAt = instant(granted(m).Add(12*time.Hour + time.Millisecond))
			a.ExpiresAt = granted(m).Add(24 * time.Hour)
		},
		"expiry beyond approval": approved(func(a *authority.Approval) { a.ExpiresAt = a.ExpiresAt.Add(-2 * time.Hour) }),
		"unapproved workspace":   approved(func(a *authority.Approval) { a.Workspaces[0].WorkspaceID = "other" }),
		"second workspace match": approved(func(a *authority.Approval) { a.Workspaces = append(a.Workspaces, a.Workspaces[0]) }),
		"other writer root":      approved(func(a *authority.Approval) { a.Workspaces[0].Root = "/other/writer" }),
		"long writer device":     src(func(m *sourcepeer.CodexSource) { m.Writer.Device = strings.Repeat("1", 21) }),
		"long writer inode":      src(func(m *sourcepeer.CodexSource) { m.Writer.Inode = strings.Repeat("1", 21) }),
		"no git metadata":        approved(func(a *authority.Approval) { a.Workspaces[0].GitMetadata = nil }),
		"other git metadata":     approved(func(a *authority.Approval) { a.Workspaces[0].GitMetadata.CommonDirectory = "/other/.git" }),
		"no history approval":    approved(func(a *authority.Approval) { a.Workspaces[0].GitHistoryApproved = false }),
		"other access":           approved(func(a *authority.Approval) { a.Workspaces[0].Access = authority.ReadAccess }),
		"write sandbox without write access": func(m *sourcepeer.CodexSource, a *authority.Approval) {
			m.Access, m.Sandbox = "read", "workspace-write"
			a.Workspaces[0].Access = authority.ReadAccess
		},
		"excluded path": approved(func(a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID: a.Workspaces[0].WorkspaceID,
				Path:        a.Workspaces[0].Root + "/secret",
			}}
		}),
		"followup protocol":       src(func(m *sourcepeer.CodexSource) { m.Followup.Protocol = "codex-app-server/v3" }),
		"followup base":           src(func(m *sourcepeer.CodexSource) { m.Followup.BaseSchemaSHA256 = strings.Repeat("a", 64) }),
		"followup is handoff":     src(func(m *sourcepeer.CodexSource) { m.Followup.SchemaSHA256 = m.HandoffSchemaSHA256 }),
		"followup is base schema": src(func(m *sourcepeer.CodexSource) { m.Followup.SchemaSHA256 = m.BaseSchemaSHA256 }),
	}
	p := newTaskPublicationFixture(t)
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m, grant := copyPublished(p.metadata), p.grant.Clone()
			if ok, err := publishedJoin(p, &m, grant); err != nil || ok == nil {
				t.Fatal("unedited pair refused", err)
			}
			change(&m, &grant)
			if got, err := publishedJoin(p, &m, grant); !errors.Is(err, taskdomain.ErrUnavailable) || got != nil {
				t.Fatal("broken fact joined", got, err)
			}
		})
	}
}

func TestTaskPublicationJoinAcceptsItsBoundaries(t *testing.T) {
	p := newTaskPublicationFixture(t)
	x, err := time.Parse(time.RFC3339Nano, p.metadata.GrantedAt)
	if err != nil {
		t.Fatal(err)
	}
	m, grant := copyPublished(p.metadata), p.grant.Clone()
	m.ExpiresAt = x.Add(12 * time.Hour).Format(time.RFC3339Nano)
	grant.ExpiresAt = x.Add(12 * time.Hour)
	m.HostGeneration, m.GrantHostGeneration = "9007199254740991", "9007199254740991"
	m.Writer.Device, m.Writer.Inode = strings.Repeat("9", 20), strings.Repeat("8", 20)
	m.Access, m.Sandbox = "read", "read-only"
	grant.Workspaces[0].Access = authority.ReadAccess
	other := grant.Workspaces[0]
	other.WorkspaceID = "other"
	grant.Workspaces = append(grant.Workspaces, other)
	grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "other", Path: other.Root + "/secret"}}
	got, err := publishedJoin(p, &m, grant)
	if err != nil || got == nil || got.Access != codexclient.WorkspaceRead || got.HostGeneration != 9007199254740991 ||
		!got.Selection.GrantedAt.Equal(x) || got.Selection.GrantedAt.Location() != time.UTC {
		t.Fatal("boundary pair refused", got, err)
	}
}

// The visit copies; the host, the scratch and a nested follow-up selection are
// rebound together. An absent follow-up stays absent.
func TestTaskPublicationReadRebindsHostScratchAndFollowupTogether(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	got, err := p.ingress.currentCodexAuthority(context.Background(), "other-host", "/other/scratch")
	if err != nil || got.Selection.Binding.HostID != "other-host" || got.Selection.ScratchRoot != "/other/scratch" || got.Followup.Selection != got.Selection {
		t.Fatal("route was not rebound together", got, err)
	}
	m := p.metadata
	m.Followup = nil
	p.publish(t, &m)
	got, err = p.ingress.currentCodexAuthority(context.Background(), "other-host", "/other/scratch")
	if err != nil || got.Selection.ScratchRoot != "/other/scratch" || got.Followup != (codexclient.FollowupQualification{}) {
		t.Fatal("absent follow-up was invented", got, err)
	}
}

// Nothing is visited for a read that cannot name a publication.
func TestTaskPublicationReadRefusesAbsentCallersAndRoutes(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var absent *ComputerIngress
	for name, read := range map[string]func() error{
		"ingress": func() error {
			_, err := absent.currentCodexAuthority(ctx, p.input.HostID, p.input.ScratchRoot)
			return err
		},
		"context": func() error {
			_, err := p.ingress.currentCodexAuthority(nil, p.input.HostID, p.input.ScratchRoot)
			return err
		},
		"cancelled": func() error {
			_, err := p.ingress.currentCodexAuthority(cancelled, p.input.HostID, p.input.ScratchRoot)
			return err
		},
		"host": func() error { _, err := p.ingress.currentCodexAuthority(ctx, "", p.input.ScratchRoot); return err },
		"scratch": func() error {
			_, err := p.ingress.currentCodexAuthority(ctx, p.input.HostID, "/")
			return err
		},
	} {
		if err := read(); err != taskdomain.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

// currentCodexAuthority reads the root's publication in one visit, as Task's
// peer does.
func (s *ComputerIngress) currentCodexAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
	return publicationpeer.New(s.contract(), envelope.ValidID).Current(ctx, hostID, scratch)
}

// publishedGrant is the grant a publication's join is given: Task's mapping of
// Computer's projection of one approval.
func publishedGrant(grant authority.Approval) publication.Grant {
	return taskapprovalpeer.Grant(computerapprovalpeer.Project(grant))
}

// The grant a source is joined with keeps the approval's order and duplicates,
// leaves the common directory empty without Git metadata and names every
// excluded workspace.
func TestTaskPublicationGrantKeepsOrderAbsentGitAndExclusions(t *testing.T) {
	expires := time.Unix(1900000000, 7)
	plain := authority.ApprovedWorkspace{
		WorkspaceID:   "plain",
		Root:          "/plain",
		Access:        authority.ReadAccess,
		ShellVerified: true,
	}
	got := publishedGrant(authority.Approval{
		Generation: 9,
		ExpiresAt:  expires,
		Workspaces: []authority.ApprovedWorkspace{plain, {
			WorkspaceID: "git",
			Root:        "/git",
			Access:      authority.WriteAccess,
			GitMetadata: &authority.GitMetadata{
				GitDirectory:    "/git/.git",
				CommonDirectory: "/common",
			},
			GitHistoryApproved: true,
		}, plain},
		ExcludedPaths: []authority.Exclusion{{
			WorkspaceID: "git",
			Path:        "a",
		}, {
			WorkspaceID: "plain",
			Path:        "b",
		}, {
			WorkspaceID: "git",
			Path:        "c",
		}},
	})
	ungit := publication.GrantWorkspace{
		WorkspaceID: "plain",
		Root:        "/plain",
		Access:      "read",
	}
	want := publication.Grant{
		Generation: 9,
		ExpiresAt:  expires,
		Workspaces: []publication.GrantWorkspace{ungit, {
			WorkspaceID:        "git",
			Root:               "/git",
			Access:             "write",
			GitCommonDirectory: "/common",
			HistoryApproved:    true,
		}, ungit},
		Excluded: []string{"git", "plain", "git"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grant %+v", got)
	}
	if empty := publishedGrant(authority.Approval{}); !reflect.DeepEqual(empty, publication.Grant{}) {
		t.Fatalf("empty approval %+v", empty)
	}
}

// A saved document with no Codex host, model policy or route is published as
// before, and what agents read of it says so with zero values.
func TestComputerPublishesWithoutACodexHostOrAModelPolicy(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.ingress.taskCurrentSource = container.TaskCurrentSource()
	ctx := context.Background()
	d, err := p.ingress.Deactivate(ctx, "bare-withdraw")
	if err != nil {
		t.Fatal(err)
	}
	facts := &peerport.DocumentFacts{Snapshot: []byte(`{"status":"parsed","tasks":null,"nativeHosts":{"generation":"1","route":null,"host":null},` +
		`"computer":{"computerId":"computer","generation":"7","workspaces":[]},"setup":{"verified":null,"reachable":"unknown","outcomeUnknown":false}}`)}
	out, err := p.ingress.Publish(ctx, "bare-publish", publishing{
		withdrawn:        *d,
		SettingsRevision: "1",
		Approval:         p.grant,
		Facts:            facts,
	})
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	agent, err := publicationpeer.Agents{
		Publication: publicationpeer.New(p.ingress.published, envelope.ValidID),
		Settings:    settingsclient.JSONDecoder{},
		Now:         time.Now,
	}.Facts(ctx)
	if err != nil || agent.Host.Path != "" || agent.Policy != nil || agent.HostGeneration != 1 || agent.Grant.Generation != p.grant.Generation {
		t.Fatal(agent, err)
	}
}
