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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/publication"
	pub "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/taskfixture"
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
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write, authority.Shell}, Network: authority.ApprovedNetwork, Commands: authority.FullCommands,
		ExpiresAt: time.UnixMilli(x.ExpiresAt.Add(time.Hour).UnixMilli()).UTC()}
	surface, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	p.selector, err = newTaskSelector(surface)
	if err != nil {
		t.Fatal(err)
	}
	p.input = PublishedCodexTaskSource{Current: i, HostID: x.Binding.HostID, ScratchRoot: x.ScratchRoot, Verifier: f.task.Pipe, Now: func() time.Time { return x.GrantedAt.Add(time.Minute) }, ChatHandle: f.input.ChatHandle, Parent: f.input.Parent}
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

// derivedPair is what a publication carries of a source and its read under one
// approval.
func derivedPair(p *taskPublicationFixture, source *sourcect.CodexSource, read *sourcect.ReadReference, approval authority.Approval) (*pub.Publication, *pub.Read, error) {
	owner := publicationpeer.Sources{Owner: fixtureTaskSource{sourceAnswer(source, read)}}
	profile := publicationsvc.Profile{Publication: publicationsvc.New(owner), ProfileID: p.ingress.peer.ProfileId}
	return profile.Joined(context.Background(), &pub.Facts{Snapshot: []byte("{}")}, publishedGrant(approval))
}

func (p *taskPublicationFixture) sourceFacts(t *testing.T, source *sourcect.CodexSource, read *sourcect.ReadReference) *computerpeer.DocumentFacts {
	t.Helper()
	p.ingress.taskCurrentSource = fixtureTaskSource{sourceAnswer(source, read)}
	return &computerpeer.DocumentFacts{Snapshot: []byte("{}")}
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
	p.approval.ExpiresAt = p.store.clock.now.Add(time.Hour)
	in := readIntentAdmission{Publication: *p.publish(t, nil), SessionId: "session", TaskId: taskID, TurnId: turnID, WorkspaceIds: []string{p.approval.Workspaces[0].WorkspaceID}}
	if out, err := p.ingress.Admit(context.Background(), "probe-free-ids", in); err != nil || out == nil {
		t.Fatal("Task and Turn IDs were not left free", out, err)
	}
}

func (p *taskPublicationFixture) read() (codexclient.AuthoritySnapshot, error) {
	return p.ingress.currentCodexAuthority(context.Background(), p.input.HostID, p.input.ScratchRoot)
}

func TestTaskPublicationRetainsOriginalClientAcrossIdenticalPublicationAndFollowup(t *testing.T) {
	p := newTaskPublicationFixture(t)
	ctx := context.Background()
	p.publish(t, &p.metadata)
	before, err := p.read()
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.selector.BeginPublishedCodex(ctx, p.input)
	if err != nil {
		t.Fatal(err)
	}
	first := p.selector.surface.handles[h.HandleId]
	created, err := first.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "published current grant"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	p.f.task.Pipe.Complete("turn-1")
	if _, err = first.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	p.publish(t, &p.metadata)
	after, err := p.read()
	if err != nil || after != before {
		t.Fatal("publication counters changed immutable selection", err)
	}
	p.f.chat.finish(t, p.f.parent)
	nextChat := chatComputerInput(true)
	nextChat.PreviousHandle = &p.f.parent.ID
	parent := p.f.chat.start(t, "follow-parent", nextChat)
	next, err := p.selector.ContinueCodex(ctx, *h, "create", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := p.selector.surface.handles[next.HandleId]
	follow, err := second.Continue(ctx, "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "same original thread"})
	if err != nil || follow.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || follow.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(follow, err)
	}
	prior, err := second.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create"})
	if err != nil || !prior.Retained || prior.Text != "retained turn-1" {
		t.Fatal(prior, err)
	}
	if p.f.task.Pipe.Launches.Load() != 1 || p.f.task.Pipe.Count("thread/start") != 1 || p.f.task.Pipe.Count("turn/start") != 2 {
		t.Fatal("retained client replaced")
	}
}

type taskPublicationVerifier struct {
	delegate         codexclient.SelectionVerifier
	armed            atomic.Bool
	entered, release chan struct{}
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

func TestTaskPublicationWithdrawalBeforeSaveBlocksPausedPhysicalVerification(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	ctx := context.Background()
	v := &taskPublicationVerifier{delegate: p.f.task.Pipe, entered: make(chan struct{}), release: make(chan struct{})}
	p.input.Verifier = v
	h, err := p.selector.BeginPublishedCodex(ctx, p.input)
	if err != nil {
		t.Fatal(err)
	}
	v.armed.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := p.selector.surface.handles[h.HandleId].Create(ctx, "held-create", taskfixture.TaskIngressCreateRequest{Message: "held before effect"})
		done <- err
	}()
	select {
	case <-v.entered:
	case <-time.After(time.Second):
		close(v.release)
		t.Fatal("physical verifier not reached")
	}
	old := p.ingress.known()
	revision := p.store.revision
	if _, err = p.ingress.Deactivate(ctx, "task-only-before-save"); err != nil {
		close(v.release)
		t.Fatal(err)
	}
	if p.ingress.known() != old || p.store.revision != revision {
		t.Fatal("negative withdrawal required disk replacement")
	}
	if _, err = p.read(); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("old publication remained current", err)
	}
	close(v.release)
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("withdrawn source admitted Create")
		}
	case <-time.After(time.Second):
		t.Fatal("Create did not settle")
	}
	if p.f.task.Pipe.Count("thread/start") != 0 || p.f.task.Pipe.Count("turn/start") != 0 {
		t.Fatal("physical Send after negative ACK")
	}
}

func TestTaskPublicationFinalQualificationWithdrawalPreventsSend(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	ctx := context.Background()
	h, err := p.selector.BeginPublishedCodex(ctx, p.input)
	if err != nil {
		t.Fatal(err)
	}
	var catalogues atomic.Int32
	cut := make(chan error, 1)
	p.f.task.Pipe.Notifications = func(r taskfixture.TaskIngressTestRPC) [][]byte {
		if r.Method == "model/list" && catalogues.Add(1) == 2 {
			_, err := p.ingress.Deactivate(ctx, "final-before-send")
			cut <- err
		}
		return nil
	}
	_, err = p.selector.surface.handles[h.HandleId].Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "withdraw while provider qualifies"})
	select {
	case e := <-cut:
		if e != nil {
			t.Fatal(e)
		}
	default:
		t.Fatal("final qualification not reached")
	}
	if err == nil || p.f.task.Pipe.Count("thread/start") != 0 || p.f.task.Pipe.Count("turn/start") != 0 {
		t.Fatal("physical effect after withdrawal", err)
	}
}

func TestTaskPublicationIsCurrentBeforeAndAfterActualComputerAdmission(t *testing.T) {
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, &p.metadata)
	before, err := p.read()
	if err != nil || p.ingress.rootState().Active() {
		t.Fatal(err)
	}
	_, err = p.ingress.Admit(context.Background(), "admit-computer", readIntentAdmission{Publication: *receipt, SessionId: "second-session", TaskId: "second-task", TurnId: "second-turn", WorkspaceIds: []string{p.metadata.WorkspaceID}})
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
			a, err := codexclient.NewSelectionAuthority(codexclient.SelectionAuthorityOptions{Selected: before, ReadCurrent: func(context.Context) (codexclient.AuthoritySnapshot, error) { return p.read() }, Verifier: p.f.task.Pipe, Now: p.input.Now})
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
				p.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: p.metadata.WorkspaceID, Path: p.metadata.Writer.Path + "/secret", RestrictionSource: authority.ComputerApprovalSource}}
				d, e := p.ingress.Deactivate(context.Background(), "restricted-withdraw")
				if e != nil {
					t.Fatal(e)
				}
				_, e = p.ingress.Publish(context.Background(), "restricted-publish", publishing{withdrawn: *d, SettingsRevision: "2", Approval: p.approval, Facts: p.sourceFacts(t, &p.metadata, nil)})
				if e == nil || p.store.updates != 1 {
					t.Fatal("unsupported restriction published", e)
				}
			case "crossed":
				p.ingress.guard.mu.Lock()
				p.ingress.rootState().SetRevision(p.ingress.rootState().Revision() + 1)
				p.ingress.guard.mu.Unlock()
			case "same-fence":
				_, e := p.ingress.Publish(context.Background(), "second-publish", publishing{withdrawn: withdrawn{Fence: receipt.Fence, StoreRevision: receipt.StoreRevision}, SettingsRevision: "2", Approval: p.approval, Facts: p.sourceFacts(t, &p.metadata, nil)})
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
	_, err = p.ingress.Publish(context.Background(), "unknown-publish", publishing{withdrawn: *d, SettingsRevision: "2", Approval: p.approval, Facts: p.sourceFacts(t, &p.metadata, nil)})
	if err == nil {
		t.Fatal("controlled lost storage ACK accepted")
	}
	if _, err = p.read(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unknown publication restored current authority", err)
	}
}

// Path-bound approval: a reboot renumbers the volume, so the approval's saved
// pair goes stale while the published writer tuple is the live witness frozen
// at route setup. Publication joins by ID, path, access and Git metadata and
// keeps the published witness for native dispatch verification.
func TestTaskPublicationAcceptsStaleSavedPairAndKeepsLiveWriterWitness(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.approval.Workspaces[0].RootIdentity = authority.RootIdentity{Device: "16777231", Inode: "1"}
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
	store := &retirementPublicationStore{taskPublicationStore: p.store, entered: make(chan struct{}), release: make(chan struct{})}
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
		return publishing{withdrawn: withdrawn{Fence: fence, StoreRevision: d.StoreRevision}, SettingsRevision: "5", Approval: p.approval, Renewable: true}
	}
	refusedBeforeClaim := func(what string, operation string, in publishing) {
		t.Helper()
		claims, updates := operationClaims(p.ingress), p.store.updates
		out, err := p.ingress.Publish(ctx, operation, in)
		if out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) || operationClaims(p.ingress) != claims || p.store.updates != updates {
			t.Fatal(what, out, err)
		}
	}
	refusedBeforeClaim("stale fence", "publish-stale", request("1"))
	p.ingress.guard.mu.Lock()
	p.ingress.rootState().SetActive(true)
	p.ingress.guard.mu.Unlock()
	refusedBeforeClaim("active fence", "publish-active", request(d.Fence))
	p.ingress.guard.mu.Lock()
	p.ingress.rootState().SetActive(false)
	p.ingress.guard.mu.Unlock()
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
	want := wire.ComputerAuthorityPublication{Fence: "2", StoreRevision: "2", SettingsRevision: "5", Generation: "7", ApprovalDigest: hex.EncodeToString(digest[:]), PublishOperationId: "publish-receipt"}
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
	if out, err := p.ingress.Publish(ctx, "publish-receipt", in); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) ||
		operationClaims(p.ingress) != claims || p.store.updates != 1 || p.ingress.known() != published {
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
		out, err := p.ingress.Publish(ctx, "publish-crossed", publishing{withdrawn: *d, SettingsRevision: "1", Approval: p.approval})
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
	out, err := p.ingress.Publish(ctx, "publish-unknown", publishing{withdrawn: *d, SettingsRevision: "2", Approval: p.approval})
	if out != nil || !accessrepo.OutcomeUnknown(err) {
		t.Fatal("unknown commit", out, err)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.rootState().Revision() != 4 || p.ingress.rootState().Active() || p.ingress.known() != retained || p.store.updates != 2 {
		t.Fatal("poison state", p.ingress.rootState().Unknown(), p.ingress.rootState().Revision(), p.ingress.known())
	}
	claims := operationClaims(p.ingress)
	if out, err := p.ingress.Deactivate(ctx, "withdraw-poisoned"); out != nil || err == nil || p.ingress.rootState().Revision() != 4 {
		t.Fatal("poisoned withdrawal", out, err)
	}
	if out, err := p.ingress.Publish(ctx, "publish-poisoned", publishing{withdrawn: withdrawn{Fence: "4", StoreRevision: "3"}, SettingsRevision: "3", Approval: p.approval}); out != nil || err == nil || p.store.updates != 2 {
		t.Fatal("poisoned publication wrote", out, err)
	}
	if route, err := p.ingress.route.Selected(); route != nil || err == nil {
		t.Fatal("poisoned route selected")
	}
	if err := p.ingress.withRenewalCurrent(ctx, nil, func() error { return nil }); err == nil {
		t.Fatal("poisoned renewal currentness")
	}
	if _, err := p.read(); !errors.Is(err, task.ErrUnknown) {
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
		out, _ := p.ingress.Publish(ctx, "publish-serialized", publishing{withdrawn: *d, SettingsRevision: "2", Approval: p.approval})
		published <- out
	}()
	<-store.entered
	admit := func(operation, turn string, receipt wire.ComputerAuthorityPublication) (*intent.Receipt, error) {
		return p.ingress.Admit(ctx, operation, readIntentAdmission{Publication: receipt, SessionId: "session-" + turn, TaskId: "task-" + turn, TurnId: turn, WorkspaceIds: []string{p.metadata.WorkspaceID}})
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
	var refused *workspacect.Failure
	if current == nil || got.out != nil || failure.Of(got.err) != failure.Refused || !errors.As(got.err, &refused) || !reflect.DeepEqual(error(refused), workspacect.StoreUnavailable()) || operationClaimed(p.ingress, "admit-old") || p.ingress.rootState().Active() {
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
		"chat": func(p *taskPublicationFixture, withdraw func()) { p.f.chat.journal.hook = withdraw },
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			admit := func(turn string, receipt wire.ComputerAuthorityPublication) (*intent.Receipt, error) {
				return p.ingress.Admit(ctx, "admit-"+turn, readIntentAdmission{Publication: receipt, SessionId: "session-" + turn, TaskId: "task-" + turn, TurnId: turn, WorkspaceIds: []string{p.metadata.WorkspaceID}})
			}
			receipt := p.publish(t, nil)
			done := make(chan error, 1)
			arrange(p, func() {
				go func() {
					_, err := p.ingress.root.DeactivateAfterAdmission(ctx, publication.DeactivateAfterAdmissionCommand{OperationID: "document-change"})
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
	in := readIntentAdmission{Publication: *p.publish(t, nil), SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{p.metadata.WorkspaceID}}
	entries := len(p.f.chat.journal.entries)
	var done <-chan error
	probe.before = func() { done = pendingWithdrawal(t, p.ingress) }
	out, err := p.ingress.Admit(ctx, "pending", in)
	if done == nil {
		t.Fatal("admission did not reach the claim")
	}
	if withdrawal := <-done; withdrawal != nil || !operationClaimed(p.ingress, "document-change") {
		t.Fatal("document withdrawal", withdrawal)
	}
	if out != nil || failure.Of(err) != failure.Refused || operationClaimed(p.ingress, "pending") {
		t.Fatal("barred admission", out, err, operationClaimed(p.ingress, "pending"))
	}
	if len(p.f.chat.journal.entries) != entries || p.store.admits != 0 {
		t.Fatal("barred admission wrote a journal", len(p.f.chat.journal.entries)-entries, p.store.admits)
	}
	// A fresh publication can use all three untouched IDs.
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
		_, err := root.root.DeactivateAfterAdmission(context.Background(), publication.DeactivateAfterAdmissionCommand{OperationID: "document-change"})
		done <- err
	}()
	for deadline := time.Now().Add(time.Second); !publication.Borrow(root.root).Withdrawing(); time.Sleep(time.Millisecond) {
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
	in := wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "1", LaunchDigest: strings.Repeat("b", 64)}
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
type rootClaimSite struct{ effects, fence, projection bool }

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
	site := rootClaimSite{effects: mutexHeld(&g.root.effects), fence: mutexHeld(&g.root.guard.mu), projection: writeHeld(&g.root.approvalProjection)}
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
	claims, err := claimcap.New(claimcap.Dependencies{Gate: probe, Revoked: root.revoked, Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable})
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

// heldRoute is the route a root holds even while the root is unknown, when
// Selected refuses it. The root is as unknown afterwards as before.
func heldRoute(s *ComputerIngress) *execution.Route {
	unknown := s.rootState().Unknown()
	s.rootState().SetUnknown(false)
	defer s.rootState().SetUnknown(unknown)
	route, _ := s.route.Selected()
	return route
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
	route := heldRoute(p.ingress)
	withdrawals := 0
	p.store.afterAdmit = func() {
		withdrawals++
		if _, err := p.ingress.rootState().Withdraw(); err != nil {
			t.Error(err)
		}
	}
	request := func(turn string) readIntentAdmission {
		return readIntentAdmission{Publication: *receipt, SessionId: "session-" + turn, TaskId: "task-" + turn, TurnId: turn, WorkspaceIds: []string{p.metadata.WorkspaceID}}
	}
	out, err := p.ingress.Admit(ctx, "admit-crossed", request("crossed"))
	if err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || out != nil || withdrawals != 1 || p.store.admits != 1 {
		t.Fatal("crossed admission", out, err, withdrawals, p.store.admits)
	}
	installed := heldRoute(p.ingress)
	if installed != route {
		t.Fatal("crossed admission installed a route")
	}
	if selected, err := p.ingress.route.Selected(); err == nil || selected != nil {
		t.Fatal("unknown root selected a route", selected)
	}
	if !p.ingress.rootState().Unknown() || p.ingress.rootState().Active() || p.ingress.rootState().Exhausted() || p.ingress.rootState().Revision() != fence+1 {
		t.Fatal("fence after the crossed admission", p.ingress.rootState().Revision(), fence)
	}
	p.store.afterAdmit = nil
	if out, err := p.ingress.Admit(ctx, "admit-replacement", request("replacement")); err == nil || out != nil || operationClaimed(p.ingress, "admit-replacement") {
		t.Fatal("replacement admission", out, err)
	}
	if out, err := p.ingress.Deactivate(ctx, "withdraw-replacement"); err == nil || out != nil || operationClaimed(p.ingress, "withdraw-replacement") {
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
	request := publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence), Approval: p.approval}
	if edit != nil {
		edit(&request)
	}
	return p.ingress.Publish(context.Background(), operation, request)
}

// The receipt is a wire value hosts compare byte for byte, and its digest is
// taken over the published approval's JSON encoding: absent collections,
// non-ASCII text, line separators and HTML-escaped characters included.
func TestPublicationReceiptIsByteStable(t *testing.T) {
	full := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7, Workspaces: []authority.ApprovedWorkspace{
		{WorkspaceID: "work", Root: "/fixture/<a&b>/über-\u2028\u2029-日本", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"},
			GitMetadata: &authority.GitMetadata{GitDirectory: "/fixture/<g>&/.git", CommonDirectory: "/fixture/.git"}, GitHistoryApproved: true, ShellVerified: true},
		{WorkspaceID: "second", Root: "/fixture/second", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "3", Inode: "4"}}},
		ExcludedPaths: []authority.Exclusion{{WorkspaceID: "work", Path: `тайна/<secret>&"q".txt`, RestrictionSource: authority.ComputerApprovalSource}},
		Capabilities:  []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		FilePolicy: authority.RootScopedFiles, ExpiresAt: time.UnixMilli(1900000000123).UTC()}
	empty := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: time.UnixMilli(1900000000000).UTC()}
	for name, tc := range map[string]struct {
		approval authority.Approval
		digest   string
	}{
		"full":  {full, "af62274c18dafcd570a173b42470450fe586af291c25f19e5a8808c9c54d39be"},
		"empty": {empty, "5497b4cd20a2ad4825f205f31c05ff757cb66edfd3224675a931726b31d2ae11"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			p.approval = tc.approval
			revision := p.store.revision
			receipt, err := p.publishOnce(t, "golden", nil)
			if err != nil {
				t.Fatal(err)
			}
			want := wire.ComputerAuthorityPublication{Fence: "2", StoreRevision: fmt.Sprint(revision + 1), SettingsRevision: "1", Generation: "7",
				ApprovalDigest: tc.digest, PublishOperationId: "golden"}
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
		"task source": {edit: func(t *testing.T, p *taskPublicationFixture, r *publishing) {
			r.Facts = p.sourceFacts(t, &p.metadata, nil)
			r.Facts.NowMillis = 9007199254740992
		}, want: task.ErrUnavailable},
		"codex selection": {edit: func(t *testing.T, p *taskPublicationFixture, r *publishing) {
			source := p.metadata
			source.VerifiedWorkspaceID = "other"
			r.Facts = p.sourceFacts(t, &source, nil)
		}, want: task.ErrUnavailable, resolved: true},
		"codex read": {edit: func(t *testing.T, p *taskPublicationFixture, r *publishing) {
			r.Facts = p.sourceFacts(t, &p.metadata, &sourcect.ReadReference{ThreadID: "thread id", TurnID: "turn"})
		}, want: task.ErrUnavailable, resolved: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			resolved := false
			var updates, claims int
			_, err := p.publishOnce(t, "refused", func(r *publishing) {
				tc.edit(t, p, r)
				if resolver := p.ingress.taskCurrentSource; resolver != nil {
					p.ingress.taskCurrentSource = sourceResolverFunc(func(ctx context.Context, in sourcect.Request) (*sourcect.Response, error) {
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
func publishedJoin(p *taskPublicationFixture, m *sourcect.CodexSource, approval authority.Approval) (*codexclient.AuthoritySnapshot, error) {
	joined, _, err := derivedPair(p, m, nil, approval)
	return codexclient.Published(joined), err
}

func copyPublished(m sourcect.CodexSource) sourcect.CodexSource {
	effort, followup := *m.Effort, *m.Followup
	m.Effort, m.Followup = &effort, &followup
	return m
}

func TestTaskPublicationJoinMapsEveryFieldIntoTheSnapshot(t *testing.T) {
	p := newTaskPublicationFixture(t)
	m := copyPublished(p.metadata)
	approval := p.approval.Clone()
	granted, err := time.Parse(time.RFC3339Nano, m.GrantedAt)
	if err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339Nano, m.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	selection := codexclient.Selection{FullShell: true,
		Binding: task.Binding{Provider: task.Codex, ProfileID: p.ingress.peer.ProfileId, ProjectID: m.ProjectID, WorkspaceID: m.WorkspaceID,
			Project:    task.Root{Path: m.Project.Path, Device: m.Project.Device, Inode: m.Project.Inode, GitCommonDirectory: m.Project.GitCommonDirectory},
			Writer:     task.Root{Path: m.Writer.Path, Device: m.Writer.Device, Inode: m.Writer.Inode, GitCommonDirectory: m.Writer.GitCommonDirectory},
			ModelAlias: m.ModelAlias, Model: m.Model, Effort: *m.Effort, ConfigDigest: m.ConfigDigest},
		ExecutablePath: m.ExecutablePath, ExecutableSHA256: m.ExecutableSHA256, SocketPath: m.SocketPath, ExpectedCodexHome: m.ExpectedCodexHome,
		Protocol: m.Protocol, SchemaSHA256: m.HandoffSchemaSHA256, Sandbox: m.Sandbox, ApprovalPolicy: m.ApprovalPolicy,
		GrantedAt: granted.UTC(), ExpiresAt: expires.UTC(),
	}
	want := codexclient.AuthoritySnapshot{
		State: codexclient.AuthorityReady, Selection: selection,
		HostGeneration: 3, ComputerGeneration: 7, GrantHostGeneration: 3, GrantComputerGeneration: 7,
		Approved: true, Access: codexclient.WorkspaceWrite,
		VerifiedWorkspaceID: m.VerifiedWorkspaceID, VerifiedComputerGeneration: 7,
		Handoff: codexclient.HandoffQualification{ExecutablePath: m.ExecutablePath, ExecutableSHA256: m.ExecutableSHA256,
			Protocol: m.Protocol, SchemaSHA256: m.HandoffSchemaSHA256, HostGeneration: 3, ProjectBoundCreateStatus: true},
		Followup: codexclient.FollowupQualification{Selection: selection, Witness: codexclient.FollowupSchemaWitness{
			Kind: m.Followup.Kind, Protocol: m.Followup.Protocol, BaseSchemaSHA256: m.Followup.BaseSchemaSHA256, SchemaSHA256: m.Followup.SchemaSHA256}},
	}
	got, err := publishedJoin(p, &m, approval)
	if err != nil || got == nil || *got != want {
		t.Fatalf("joined snapshot = %+v, %v; want %+v", got, err, want)
	}
	m.Effort, m.Followup = nil, nil
	want.Selection.Binding.Effort, want.Followup = "", codexclient.FollowupQualification{}
	if got, err = publishedJoin(p, &m, approval); err != nil || got == nil || *got != want {
		t.Fatalf("absent effort and follow-up = %+v, %v; want %+v", got, err, want)
	}
	if got, err = publishedJoin(p, nil, authority.Approval{}); err != nil || got != nil {
		t.Fatal("absent source was not an absent selection", got, err)
	}
}

func TestTaskPublicationJoinRefusesEachBrokenFact(t *testing.T) {
	type edit = func(*sourcect.CodexSource, *authority.Approval)
	source := func(f func(*sourcect.CodexSource)) edit {
		return func(m *sourcect.CodexSource, _ *authority.Approval) { f(m) }
	}
	approved := func(f func(*authority.Approval)) edit {
		return func(_ *sourcect.CodexSource, a *authority.Approval) { f(a) }
	}
	instant := func(x time.Time) string { return x.Format(time.RFC3339Nano) }
	granted := func(m *sourcect.CodexSource) time.Time {
		x, _ := time.Parse(time.RFC3339Nano, m.GrantedAt)
		return x
	}
	cases := map[string]edit{
		"invalid wire value":     source(func(m *sourcect.CodexSource) { m.ProjectID = "" }),
		"unbound create status":  source(func(m *sourcect.CodexSource) { m.ProjectBoundCreateStatus = false }),
		"base is handoff schema": source(func(m *sourcect.CodexSource) { m.BaseSchemaSHA256 = m.HandoffSchemaSHA256 }),
		"zero host generation":   source(func(m *sourcect.CodexSource) { m.HostGeneration, m.GrantHostGeneration = "0", "0" }),
		"unsafe host generation": source(func(m *sourcect.CodexSource) {
			m.HostGeneration, m.GrantHostGeneration = "9007199254740992", "9007199254740992"
		}),
		"text host generation":   source(func(m *sourcect.CodexSource) { m.HostGeneration, m.GrantHostGeneration = "x", "x" }),
		"crossed host grant":     source(func(m *sourcect.CodexSource) { m.GrantHostGeneration = "4" }),
		"crossed computer grant": source(func(m *sourcect.CodexSource) { m.GrantComputerGeneration = "8" }),
		"crossed verified":       source(func(m *sourcect.CodexSource) { m.VerifiedComputerGeneration = "8" }),
		"crossed approval":       approved(func(a *authority.Approval) { a.Generation = 8 }),
		"unverified workspace":   source(func(m *sourcect.CodexSource) { m.VerifiedWorkspaceID = "other" }),
		"crossed git directory":  source(func(m *sourcect.CodexSource) { m.Project.GitCommonDirectory = "/other/.git" }),
		"relative project":       source(func(m *sourcect.CodexSource) { m.Project.Path = "relative" }),
		"root executable":        source(func(m *sourcect.CodexSource) { m.ExecutablePath = "/" }),
		"unclean socket":         source(func(m *sourcect.CodexSource) { m.SocketPath = "/a/../socket" }),
		"trailing home":          source(func(m *sourcect.CodexSource) { m.ExpectedCodexHome += "/" }),
		"empty home segment":     source(func(m *sourcect.CodexSource) { m.ExpectedCodexHome = "/a//home" }),
		"dot socket segment":     source(func(m *sourcect.CodexSource) { m.SocketPath = "/a/./socket" }),
		"nul socket":             source(func(m *sourcect.CodexSource) { m.SocketPath = "/a\x00b" }),
		"long socket":            source(func(m *sourcect.CodexSource) { m.SocketPath = "/" + strings.Repeat("a", 4096) }),
		"unparsed grant":         source(func(m *sourcect.CodexSource) { m.GrantedAt = "yesterday" }),
		"unparsed expiry":        source(func(m *sourcect.CodexSource) { m.ExpiresAt = "tomorrow" }),
		"sub-millisecond grant":  source(func(m *sourcect.CodexSource) { m.GrantedAt = instant(granted(m).Add(time.Microsecond)) }),
		"sub-millisecond expiry": source(func(m *sourcect.CodexSource) { m.ExpiresAt = instant(granted(m).Add(time.Hour + time.Microsecond)) }),
		"expiry at grant":        source(func(m *sourcect.CodexSource) { m.ExpiresAt = m.GrantedAt }),
		"grant beyond twelve hours": func(m *sourcect.CodexSource, a *authority.Approval) {
			m.ExpiresAt = instant(granted(m).Add(12*time.Hour + time.Millisecond))
			a.ExpiresAt = granted(m).Add(24 * time.Hour)
		},
		"expiry beyond approval": approved(func(a *authority.Approval) { a.ExpiresAt = a.ExpiresAt.Add(-2 * time.Hour) }),
		"unapproved workspace":   approved(func(a *authority.Approval) { a.Workspaces[0].WorkspaceID = "other" }),
		"second workspace match": approved(func(a *authority.Approval) { a.Workspaces = append(a.Workspaces, a.Workspaces[0]) }),
		"other writer root":      approved(func(a *authority.Approval) { a.Workspaces[0].Root = "/other/writer" }),
		"long writer device":     source(func(m *sourcect.CodexSource) { m.Writer.Device = strings.Repeat("1", 21) }),
		"long writer inode":      source(func(m *sourcect.CodexSource) { m.Writer.Inode = strings.Repeat("1", 21) }),
		"no git metadata":        approved(func(a *authority.Approval) { a.Workspaces[0].GitMetadata = nil }),
		"other git metadata":     approved(func(a *authority.Approval) { a.Workspaces[0].GitMetadata.CommonDirectory = "/other/.git" }),
		"no history approval":    approved(func(a *authority.Approval) { a.Workspaces[0].GitHistoryApproved = false }),
		"other access":           approved(func(a *authority.Approval) { a.Workspaces[0].Access = authority.ReadAccess }),
		"write sandbox without write access": func(m *sourcect.CodexSource, a *authority.Approval) {
			m.Access, m.Sandbox = "read", "workspace-write"
			a.Workspaces[0].Access = authority.ReadAccess
		},
		"excluded path": approved(func(a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: a.Workspaces[0].WorkspaceID, Path: a.Workspaces[0].Root + "/secret"}}
		}),
		"followup protocol":       source(func(m *sourcect.CodexSource) { m.Followup.Protocol = "codex-app-server/v3" }),
		"followup base":           source(func(m *sourcect.CodexSource) { m.Followup.BaseSchemaSHA256 = strings.Repeat("a", 64) }),
		"followup is handoff":     source(func(m *sourcect.CodexSource) { m.Followup.SchemaSHA256 = m.HandoffSchemaSHA256 }),
		"followup is base schema": source(func(m *sourcect.CodexSource) { m.Followup.SchemaSHA256 = m.BaseSchemaSHA256 }),
	}
	p := newTaskPublicationFixture(t)
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m, approval := copyPublished(p.metadata), p.approval.Clone()
			if ok, err := publishedJoin(p, &m, approval); err != nil || ok == nil {
				t.Fatal("unedited pair refused", err)
			}
			change(&m, &approval)
			if got, err := publishedJoin(p, &m, approval); !errors.Is(err, task.ErrUnavailable) || got != nil {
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
	m, approval := copyPublished(p.metadata), p.approval.Clone()
	m.ExpiresAt = x.Add(12 * time.Hour).Format(time.RFC3339Nano)
	approval.ExpiresAt = x.Add(12 * time.Hour)
	m.HostGeneration, m.GrantHostGeneration = "9007199254740991", "9007199254740991"
	m.Writer.Device, m.Writer.Inode = strings.Repeat("9", 20), strings.Repeat("8", 20)
	m.Access, m.Sandbox = "read", "read-only"
	approval.Workspaces[0].Access = authority.ReadAccess
	other := approval.Workspaces[0]
	other.WorkspaceID = "other"
	approval.Workspaces = append(approval.Workspaces, other)
	approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "other", Path: other.Root + "/secret"}}
	got, err := publishedJoin(p, &m, approval)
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

// A published selection refuses a withdrawn lifetime first, then a publication
// of another backend, then whatever its own read refuses. None of them reaches a
// provider or issues an address.
func TestTaskPublicationBeginRefusesInOrderBeforeAnyEffect(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, c := range map[string]struct {
		change func(*taskPublicationFixture, *PublishedCodexTaskSource)
		ctx    context.Context
		want   string
	}{
		"unpublished":    {nil, ctx, "TASK_RUNTIME_UNAVAILABLE"},
		"no-publication": {func(_ *taskPublicationFixture, in *PublishedCodexTaskSource) { in.Current = nil }, ctx, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		"other-owner": {func(p *taskPublicationFixture, _ *PublishedCodexTaskSource) {
			p.publish(t, &p.metadata)
			p.ingress.ownerID = "other"
		}, ctx, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		"other-backend": {func(p *taskPublicationFixture, _ *PublishedCodexTaskSource) {
			p.publish(t, &p.metadata)
			p.ingress.peer.BackendGeneration = "restarted"
		}, ctx, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		"route": {func(p *taskPublicationFixture, in *PublishedCodexTaskSource) {
			p.publish(t, &p.metadata)
			in.ScratchRoot = "relative"
		}, ctx, "TASK_RUNTIME_UNAVAILABLE"},
		"nil-context": {nil, nil, "TASK_RUNTIME_INPUT_INVALID"},
		"cancelled":   {nil, cancelled, ""},
		"closed": {func(p *taskPublicationFixture, in *PublishedCodexTaskSource) {
			in.Current = nil
			if err := p.f.profile.Close(ctx); err != nil {
				t.Fatal(err)
			}
		}, ctx, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			input := p.input
			if c.change != nil {
				c.change(p, &input)
			}
			h, err := p.selector.BeginPublishedCodex(c.ctx, input)
			failure, coded := err.(*taskfixture.TaskRuntimeFailure)
			switch {
			case h != nil || err == nil:
				t.Fatal("refused publication was selected", h, err)
			case c.want == "" && err != task.ErrUnavailable:
				t.Fatal("withdrawn lifetime", err)
			case c.want != "" && (!coded || failure.Code != c.want):
				t.Fatal(err, "want", c.want)
			}
			if len(p.selector.surface.handles) != 0 || p.f.task.Pipe.Launches.Load() != 0 || len(p.f.task.Store.Ops) != 0 {
				t.Fatal("refusal had an effect")
			}
		})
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
		if err := read(); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

// currentCodexAuthority is the authority half of one current publication read.
func (s *ComputerIngress) currentCodexAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
	a, _, err := s.currentCodexPublication(ctx, hostID, scratch)
	return a, err
}

// publishedGrant is the grant a publication's join is given: Task's mapping of
// Computer's projection of one approval.
func publishedGrant(approval authority.Approval) pub.Grant {
	return approvalpeer.Grant(approvalct.Project(approval))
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
	origin, source := publicationpeer.New(input.Current.contract(), envelope.ValidID).Published(codexclient.PublishedTurn{HostID: input.HostID, ScratchRoot: input.ScratchRoot, Verifier: input.Verifier, Now: input.Now})
	start := profile.Start{Selector: s.selector, Origin: origin, Source: source, Delivery: input.Delivery}
	return taskSelectorHandle(start.Begin(ctx, profile.BeginCommand{ChatHandle: input.ChatHandle, Parent: task.Parent(input.Parent)}))
}

// The grant a source is joined with keeps the approval's order and duplicates,
// leaves the common directory empty without Git metadata and names every
// excluded workspace.
func TestTaskPublicationGrantKeepsOrderAbsentGitAndExclusions(t *testing.T) {
	expires := time.Unix(1900000000, 7)
	plain := authority.ApprovedWorkspace{WorkspaceID: "plain", Root: "/plain", Access: authority.ReadAccess, ShellVerified: true}
	got := publishedGrant(authority.Approval{Generation: 9, ExpiresAt: expires,
		Workspaces:    []authority.ApprovedWorkspace{plain, {WorkspaceID: "git", Root: "/git", Access: authority.WriteAccess, GitMetadata: &authority.GitMetadata{GitDirectory: "/git/.git", CommonDirectory: "/common"}, GitHistoryApproved: true}, plain},
		ExcludedPaths: []authority.Exclusion{{WorkspaceID: "git", Path: "a"}, {WorkspaceID: "plain", Path: "b"}, {WorkspaceID: "git", Path: "c"}}})
	ungit := pub.GrantWorkspace{WorkspaceID: "plain", Root: "/plain", Access: "read"}
	want := pub.Grant{Generation: 9, ExpiresAt: expires,
		Workspaces: []pub.GrantWorkspace{ungit, {WorkspaceID: "git", Root: "/git", Access: "write", GitCommonDirectory: "/common", HistoryApproved: true}, ungit},
		Excluded:   []string{"git", "plain", "git"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grant %+v", got)
	}
	if empty := publishedGrant(authority.Approval{}); !reflect.DeepEqual(empty, pub.Grant{}) {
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
	facts := &computerpeer.DocumentFacts{Snapshot: []byte(`{"status":"parsed","tasks":null,"nativeHosts":{"generation":"1","route":null,"host":null},` +
		`"computer":{"computerId":"computer","generation":"7","workspaces":[]},"setup":{"verified":null,"reachable":"unknown","outcomeUnknown":false}}`)}
	out, err := p.ingress.Publish(ctx, "bare-publish", publishing{withdrawn: *d, SettingsRevision: "1", Approval: p.approval, Facts: facts})
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	agent, err := publicationpeer.Agents{Publication: publicationpeer.New(p.ingress.published, envelope.ValidID), Settings: settingsnative.JSONDecoder{}, Now: time.Now}.Facts(ctx)
	if err != nil || agent.Host.Path != "" || agent.Policy != nil || agent.HostGeneration != 1 || agent.Grant.Generation != p.approval.Generation {
		t.Fatal(agent, err)
	}
}
