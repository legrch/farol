package settings

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	claudecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claude"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

type approvalGate struct {
	calls int
	fail  bool
}

func (g *approvalGate) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	g.calls++
	if g.fail {
		return errPort
	}
	return inspect(repoport.ApprovalStatus{}, nil)
}

func rawComputer() authority.Approval {
	return authority.Approval{
		OwnerID:      "owner",
		ComputerID:   computerID,
		Generation:   1,
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.FullCommands,
		Network:      authority.ApprovedNetwork,
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell, authority.Write},
		ExpiresAt:    time.Now().Add(time.Hour).Truncate(time.Millisecond),
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: folderID,
			Root:        "/a",
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
	}
}

func claudeChange(commands authority.Commands) settings.Change {
	return settings.ChangeClaude(claude.Grant{
		Enabled:  true,
		Commands: commands,
		Folders: []claude.Folder{{
			WorkspaceID: folderID,
			Access:      authority.ReadAccess,
		}},
	})
}

func withClaude(t *testing.T, commands authority.Commands) *document.Object {
	t.Helper()
	d, err := claudeChange(commands)(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// claudeOver is the projection the writer under test drives.
func claudeOver(store capabilityport.OwnerApprovals) *claudecap.Capability {
	return claudecap.New(claudecap.Deps{
		Owner:   "owner",
		BuildID: strings.Repeat("c", 64),
		Store:   store,
		Pointer: &atomic.Pointer[claudecap.Choices]{},
	})
}

func projection(s *Capability) *claudecap.Capability {
	return s.deps.Claude.(*claudecap.Capability)
}

func startClaude(t *testing.T, d *document.Object, store capabilityport.OwnerApprovals) (*Capability, *world) {
	t.Helper()
	w := &world{
		t:    t,
		file: d,
		on:   map[string]func(){},
	}
	s := New(settingsfixture.Complete(Deps{
		Documents: w,
		History:   w,
		BuildID:   strings.Repeat("c", 64),
		Claude:    claudeOver(store),
	}))
	outcome(t, s.Initialize(t.Context(), false), Done, "")
	return s, w
}

func expectClaude(t *testing.T, s *Capability, want authority.Commands) {
	t.Helper()
	got := projection(s).Project(rawComputer())
	if want == "" {
		if got != nil {
			t.Fatalf("unexpected approval %v", got)
		}
		return
	}
	if got == nil || got.Commands != want || got.Network != authority.NoNetwork {
		t.Fatalf("projected %v, want commands %q without network", got, want)
	}
}

func TestClaudeStore(t *testing.T) {
	const restricted = authority.WorkspaceCommands
	const read = authority.NoCommands
	for _, row := range []struct {
		name    string
		initial authority.Commands
		change  settings.Change
		save    error
		loads   int
		during  authority.Commands
		after   authority.Commands
		calls   int
	}{
		{
			name:    "unrelated revision",
			initial: restricted,
			change:  settings.Revised,
			during:  restricted,
			after:   restricted,
			calls:   1,
		},
		{
			name:    "reduction",
			initial: restricted,
			change:  claudeChange(read),
			after:   read,
			calls:   3,
		},
		{
			name:    "expansion",
			initial: read,
			change:  claudeChange(restricted),
			after:   restricted,
			calls:   3,
		},
		{
			name:    "evidence alone",
			initial: restricted,
			change: func(d *document.Object) (*document.Object, error) {
				return settings.Revised(d.With("setup.computer.verified.buildId", strings.Repeat("a", 64)))
			},
			after: read,
			calls: 3,
		},
		{
			name:    "same choices in a new grant generation",
			initial: restricted,
			change: func(d *document.Object) (*document.Object, error) {
				return settings.Revised(d.With("connectors.claude.generation", float64(3)))
			},
			after: restricted,
			calls: 3,
		},
		{
			name:    "off",
			initial: restricted,
			change:  settings.ChangeClaude(claude.Default()),
			calls:   2,
		},
		{
			name:    "refused save",
			initial: restricted,
			change:  claudeChange(read),
			save:    errPort,
			after:   restricted,
			calls:   3,
		},
		{
			name:    "unread replacement",
			initial: restricted,
			change:  claudeChange(read),
			loads:   2,
			calls:   2,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			gate := &approvalGate{}
			s, w := startClaude(t, withClaude(t, row.initial), gate)
			expectClaude(t, s, row.initial)
			w.save = row.save
			w.loads = row.loads
			seen := false
			w.on["saved"] = func() {
				seen = true
				expectClaude(t, s, row.during)
			}
			leave := s.enter(t.Context())
			result := s.store(t.Context(), writing{change: row.change})
			leave()
			if !seen || gate.calls != row.calls {
				t.Fatalf("save seen %v, Store reads %d, outcome %v", seen, gate.calls, result.Status)
			}
			expectClaude(t, s, row.after)
			if row.loads != 0 {
				if s.Reread(t.Context()) == nil {
					t.Fatal("missing durable readback")
				}
				expectClaude(t, s, read)
			}
		})
	}
}

func TestClaudeStartAndWithdrawal(t *testing.T) {
	for _, name := range []string{"cut", "quiesce", "lost", "retire", "off", "absent", "failed Store"} {
		t.Run(name, func(t *testing.T) {
			d := withClaude(t, authority.WorkspaceCommands)
			gate := &approvalGate{}
			switch name {
			case "absent":
				d = verified(t)
			case "off":
				d = d.With("connectors.claude.enabled", false)
			case "failed Store":
				gate.fail = true
			}
			s, _ := startClaude(t, d, gate)
			switch name {
			case "cut", "quiesce", "lost", "retire":
				expectClaude(t, s, authority.WorkspaceCommands)
				switch name {
				case "cut":
					s.Cut(t.Context())
				case "quiesce":
					s.Quiesce(t.Context())
				case "lost":
					s.lose()
				case "retire":
					if err := s.Retire(); err != nil {
						t.Fatal(err)
					}
				}
				expectClaude(t, s, "")
				s.Reread(t.Context())
			case "failed Store":
				gate.fail = false
				s.Reread(t.Context())
				if gate.calls != 1 {
					t.Fatal("start did not try the protected read once")
				}
			default:
				if gate.calls != 0 {
					t.Fatal("disabled grant reached the Store")
				}
			}
			expectClaude(t, s, "")
		})
	}
}

// waitingStore signals the exact protected read a settings writer requests.
// The real Store owns the gate and runs the callback.
type waitingStore struct {
	capabilityport.OwnerApprovals
	requested chan struct{}
}

func (w *waitingStore) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	if w.requested != nil {
		close(w.requested)
		w.requested = nil
	}
	return w.OwnerApprovals.WithOwnerApproval(ctx, inspect)
}

// A start that already reads the old projection waits at the lifecycle
// boundary. The session double records any attempt to open after the edit.
type delayedClaude struct {
	capabilityport.StartLifecycle
	capabilityport.StartSession
	capabilityport.LocalCommands
	once     sync.Once
	ready    chan struct{}
	resume   chan struct{}
	receipt  identity.Publication
	accept   bool
	member   clientport.MemberLaunch
	view     capabilityport.OwnerApprovals
	commands authority.Commands
	opens    int
}

func (d *delayedClaude) Revision(context.Context) (connector.StartRevision, error) {
	d.once.Do(func() {
		close(d.ready)
	})
	<-d.resume
	return connector.StartRevision{Lifetime: "root"}, nil
}

func (d *delayedClaude) Open(ctx context.Context, in capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	d.opens++
	if d.view != nil {
		err := d.view.WithOwnerApproval(ctx, func(_ repoport.ApprovalStatus, a *authority.Approval) error {
			if a == nil {
				return errPort
			}
			d.commands = a.Commands
			if a.Commands == authority.NoCommands && slices.Contains(a.Capabilities, authority.Shell) {
				return errPort
			}
			return nil
		})
		if err != nil {
			return capabilityport.Opened{}, &domain.OpenError{}
		}
	}
	if !d.accept {
		return capabilityport.Opened{}, &domain.OpenError{}
	}
	d.member = clientport.MemberLaunch{
		SHA256:        strings.Repeat("a", 64),
		LifecycleRoot: "/private/local",
	}
	d.member.Opened.Endpoint.Binding = identity.Binding{
		BuildID:             "build",
		RuntimeID:           in.RuntimeID,
		ConnectorGeneration: strconv.FormatUint(in.ConnectorGeneration, 10),
	}
	d.member.Opened.AdmissionOperationID = in.OperationID
	d.member.Opened.Commands = d.commands
	return capabilityport.Opened{
		LaunchFile:   "/run/computer-go-launch.json",
		LaunchSHA256: d.member.SHA256,
	}, nil
}

func (d *delayedClaude) Load(string) (clientport.MemberLaunch, error) {
	return d.member, nil
}

func (d *delayedClaude) Prepare(context.Context, capabilityport.LifecyclePrepareParams) error {
	return nil
}

func (d *delayedClaude) Admit(identity.Client) error {
	return nil
}

type launchPointer struct {
	repoport.ClaudeLaunch
}

func (launchPointer) PublishLaunch(context.Context, claude.Launch) error {
	return nil
}

func (d *delayedClaude) Changed() <-chan struct{} {
	return nil
}

func (d *delayedClaude) Acknowledged(context.Context, uint64) (identity.Publication, error) {
	return d.receipt, nil
}

func TestClaudeStoreCallback(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	raw := rawComputer()
	repo, err := accessrepo.Create(root, accessrepo.Binding{
		ProfileID:  "profile",
		OwnerID:    raw.OwnerID,
		ComputerID: raw.ComputerID,
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if err := repo.UpdateApproval(t.Context(), repoport.ApprovalParams{Approval: raw}); err != nil {
		t.Fatal(err)
	}
	store := accessrepo.NewPublication(func() accessrepo.Held { return repo })
	protected := &waitingStore{OwnerApprovals: store}
	s, w := startClaude(t, withClaude(t, authority.WorkspaceCommands), protected)
	command := Replacing{
		Scope:      scope,
		Expected:   slotFor(t, s),
		Next:       pending(),
		Invalidate: true,
	}
	view := grantcap.NewView(grantcap.ViewDeps{
		Store:      store,
		Projection: projection(s),
	})
	bridge := &delayedClaude{
		ready:  make(chan struct{}),
		resume: make(chan struct{}),
	}
	service := claudesvc.New(claudesvc.Deps{
		Settings:    s,
		Projection:  projection(s),
		View:        view,
		Publication: bridge,
		Lifecycle:   bridge,
		Session:     bridge,
		Timers:      systemTimers{},
		BuildID:     "build",
		IDs:         freshIDs(func() string { return "id" }),
	})
	followClaude(t, service)
	select {
	case <-bridge.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the start missed the lifecycle")
	}
	entered := make(chan struct{})
	protected.requested = entered
	saved := make(chan struct{})
	finished := make(chan *Replaced, 1)
	w.on["saved"] = func() {
		close(saved)
		// The Store holds one reader. A second queues while the conditional
		// writer still owns the turn.
		started := make(chan struct{})
		result := make(chan error, 1)
		err := store.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, original *authority.Approval) error {
			if original == nil || !authority.SameApprovalPolicy(*original, raw) {
				t.Error("the raw approval changed")
			}
			go func() {
				close(started)
				result <- view.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, projected *authority.Approval) error {
					if projected != nil {
						t.Error("a waiting reader received the withdrawn approval")
					}
					return nil
				})
			}()
			<-started
			return nil
		})
		if err != nil {
			t.Error(err)
			return
		}
		if err := <-result; err != nil {
			t.Error(err)
		}
	}
	err = view.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, a *authority.Approval) error {
		if a == nil || a.Commands != authority.WorkspaceCommands {
			t.Fatal("missing restricted approval")
		}
		go func() {
			finished <- s.Replace(t.Context(), command)
		}()
		select {
		case <-entered:
		case <-saved:
			t.Error("saved before asking the Store")
			return nil
		case <-time.After(5 * time.Second):
			t.Fatal("writer never reached the approval gate")
		}
		expectClaude(t, s, authority.WorkspaceCommands)
		select {
		case <-saved:
			t.Error("saved before the Store callback returned")
		case <-time.After(50 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := <-finished; got.Written != document.Committed {
		t.Fatal(got.Written)
	}
	close(bridge.resume)
	if state := settledClaude(t, service); state.Phase != claude.Off || bridge.opens != 0 {
		t.Fatal("the delayed start opened after invalidation", state, bridge.opens)
	}
	expectClaude(t, s, "")
	err = view.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, a *authority.Approval) error {
		if a != nil {
			t.Fatal("the next read saw invalidated evidence")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestClaudeConditionalWrite(t *testing.T) {
	for _, refused := range []bool{false, true} {
		before := withClaude(t, authority.WorkspaceCommands).With("computer.commands", string(authority.FullCommands))
		s, w, service, bridge, store := claudeWriter(t, before)
		original := store.raw.Clone()
		bridge.accept = true
		if before.Text("computer.commands") != string(authority.FullCommands) || before.Text("computer.filePolicy") != string(authority.RootScopedFiles) {
			t.Fatal("conditional write needs Full commands on approved roots")
		}
		expectClaude(t, s, authority.WorkspaceCommands)
		ready := bridge.ready
		followClaude(t, service)
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("no lifecycle read")
		}
		want := authority.NoCommands
		written := document.Committed
		if refused {
			w.save = errPort
			want = authority.WorkspaceCommands
			written = document.NotWritten
		}
		seen := false
		w.on["saved"] = func() {
			seen = true
			if projection(s).Project(rawComputer()) != nil {
				t.Error("the reader still sees shell access during the write")
			}
		}
		got := replace(t, s, Replacing{
			Expected:   slotFor(t, s),
			Next:       pending(),
			Invalidate: true,
		})
		close(bridge.resume)
		state := settledClaude(t, service)
		if state.Phase != claude.Ready || state.Commands != refused || bridge.opens != 1 || bridge.commands != want {
			t.Fatal("delayed launch", state, bridge.opens, bridge.commands)
		}
		after := s.Current(t.Context())
		same, err := settings.SameApproval(before, after)
		if err != nil || !same || before.Count("computer.generation") != after.Count("computer.generation") {
			t.Fatal("the saved approval changed", err)
		}
		if !reflect.DeepEqual(original, store.raw) {
			t.Fatal("the raw approval changed")
		}
		if !refused {
			projected := projection(s).Project(store.raw)
			if projected == nil || len(projected.Workspaces) != 1 || slices.Contains(projected.Capabilities, authority.Shell) || projected.Commands != authority.NoCommands {
				t.Fatal("expected files alone", projected)
			}
		}
		if !seen || got.Written != written {
			t.Fatal(seen, got.Written)
		}
		expectClaude(t, s, want)
	}
}

func TestClaudeRereadExternalChange(t *testing.T) {
	s, w := startClaude(t, withClaude(t, authority.WorkspaceCommands), &approvalGate{})
	w.file = withClaude(t, authority.NoCommands)
	if s.Reread(t.Context()) == nil {
		t.Fatal("missing document")
	}
	expectClaude(t, s, authority.NoCommands)
}

func TestClaudeAfterHostFloor(t *testing.T) {
	doc, err := settings.RecordHost(provenCodex(t), "2026-10-04T10:00:00.000Z")(withClaude(t, authority.WorkspaceCommands))
	if err != nil {
		t.Fatal(err)
	}
	s, w := startClaude(t, doc, &approvalGate{})
	expectClaude(t, s, authority.WorkspaceCommands)
	w.save = errPort
	got := s.Change(t.Context(), request.Change{
		Host: true,
		Rule: settings.HostFailed("unreachable", ""),
	})
	if got.Status == Done || s.floor == 0 || got.Document.At("nativeHosts.codex.taskSource") != nil {
		t.Fatal(got.Status, s.floor)
	}
	expectClaude(t, s, authority.WorkspaceCommands)
	// A pause for the choices that are published already withdraws nothing.
	changed := projection(s).Changed()
	projection(s).Pause(t.Context(), s.Current(t.Context()))
	select {
	case <-changed:
		t.Fatal("the projection differs from the floored document")
	default:
	}
	expectClaude(t, s, authority.WorkspaceCommands)
}

func TestWithdrawChoiceOnStop(t *testing.T) {
	s, _ := startClaude(t, withClaude(t, authority.WorkspaceCommands), &approvalGate{})
	changed := projection(s).Changed()
	if err := s.StopOwnWork(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("no withdrawal signal")
	}
	expectClaude(t, s, "")
	if changed == projection(s).Changed() {
		t.Fatal("the subscription was reused")
	}
}

func TestPublicationWithoutAChoiceEditKeepsSubscription(t *testing.T) {
	s, w := startClaude(t, verified(t), &approvalGate{})
	if !s.Attach(w) {
		t.Fatal("not bound")
	}
	before := projection(s).Changed()
	result := s.Publish(t.Context(), Left{})
	if result.Status != Done || before != projection(s).Changed() {
		t.Fatal("publication changed the Settings subscription", result.Status)
	}
}

func followClaude(t *testing.T, service *claudesvc.Service) {
	t.Helper()
	if err := service.FollowClaude(t.Context(), claudesvc.FollowClaudeCommand{Background: true}); err != nil {
		t.Fatal(err)
	}
}

// settledClaude waits for the end of the start or stop that is under way.
func settledClaude(t *testing.T, service *claudesvc.Service) claude.State {
	t.Helper()
	var query claudesvc.ObserveClaudeQuery
	for {
		got, err := service.ObserveClaude(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if got.State.Phase != claude.Starting && got.State.Phase != claude.Stopping {
			return got.State
		}
		query.Generation = got.State.Generation
	}
}

type claudeStore struct {
	repoport.Participants
	raw authority.Approval
}

func (a *claudeStore) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	return inspect(repoport.ApprovalStatus{ApprovalPresent: true}, &a.raw)
}

type waitingPublisher struct {
	*world
	release chan struct{}
}

func (b *waitingPublisher) Withdraw(ctx context.Context) (peerport.DocumentPublisher, error) {
	_, err := b.world.Withdraw(ctx)
	return b, err
}

func (b *waitingPublisher) Publish(ctx context.Context, params peerport.PublishParams) (bool, error) {
	ok, err := b.world.Publish(ctx, params)
	<-b.release
	return ok, err
}

func claudeWriter(t *testing.T, before *document.Object) (*Capability, *world, *claudesvc.Service, *delayedClaude, *claudeStore) {
	t.Helper()
	store := &claudeStore{raw: rawComputer()}
	w := &world{
		t:    t,
		file: before,
		on:   map[string]func(){},
	}
	deps := Deps{
		Documents:   w,
		Held:        &w.mark,
		Timers:      systemTimers{},
		History:     w,
		Tasks:       w,
		Leases:      w,
		Reservation: booking{settled: (&holds{}).Hold},
		Deadlines:   systemclock.System{},
		BuildID:     strings.Repeat("c", 64),
		Claude:      claudeOver(store),
	}
	s := New(settingsfixture.Complete(deps))
	outcome(t, s.Initialize(t.Context(), false), Done, "")
	if !s.Attach(w) {
		t.Fatal("missing publication")
	}
	view := grantcap.NewView(grantcap.ViewDeps{
		Store:      store,
		Projection: projection(s),
	})
	bridge := &delayedClaude{
		view:   view,
		ready:  make(chan struct{}),
		resume: make(chan struct{}),
	}
	service := claudesvc.New(claudesvc.Deps{
		Settings:    s,
		Projection:  projection(s),
		View:        view,
		Publication: bridge,
		Lifecycle:   bridge,
		Session:     bridge,
		Timers:      systemTimers{},
		BuildID:     "build",
		Root:        "/private/local",
		Pointer:     launchPointer{},
		Entry:       bridge,
		Commands:    bridge,
		IDs:         freshIDs(func() string { return "id" }),
	})
	return s, w, service, bridge, store
}

func TestClaudeRestorePausesBeforeServing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		before := withClaude(t, authority.WorkspaceCommands)
		s, w, service, bridge, _ := claudeWriter(t, before)
		pub := &waitingPublisher{
			world:   w,
			release: make(chan struct{}),
		}
		s.authority = pub
		s.unserved()
		ready := bridge.ready
		followClaude(t, service)
		<-ready
		var err error
		w.file, err = claudeChange(authority.NoCommands)(before)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan *Restored, 1)
		go func() { result <- s.Restore(t.Context()) }()
		synctest.Wait()
		if before.Count("computer.generation") != w.file.Count("computer.generation") {
			t.Error("the external change moved the Computer generation")
		}
		if !w.served || w.published != w.file || settings.Claude(s.Current(t.Context())).Commands != authority.NoCommands {
			t.Error("the new receipt must be visible while the writer holds the turn")
		}
		for range 3 {
			if err := bridge.view.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, grant *authority.Approval) error {
				if grant != nil {
					return errPort
				}
				return nil
			}); err != nil {
				t.Error("a read saw the old grant under the new receipt", err)
			}
		}
		bridge.receipt.Fence = "2"
		close(bridge.resume)
		synctest.Wait()
		if bridge.opens != 0 {
			t.Error("the delayed start opened during adoption")
		}
		close(pub.release)
		if got := <-result; got.Status != Done || got.Owed {
			t.Fatal(got)
		}
		expectClaude(t, s, authority.NoCommands)
	})
}

func TestClaudeSavedOffAfterFailedStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, service, bridge, _ := claudeWriter(t, withClaude(t, authority.WorkspaceCommands))
		close(bridge.resume)
		if err := service.FollowClaude(t.Context(), claudesvc.FollowClaudeCommand{Background: true}); err != nil {
			t.Fatal(err)
		}
		defer service.StopClaude(t.Context())
		state := func() claude.State {
			got, err := service.ObserveClaude(t.Context(), claudesvc.ObserveClaudeQuery{})
			if err != nil {
				t.Fatal(err)
			}
			return got.State
		}
		synctest.Wait()
		if state().Code != claude.CodeStartFailed {
			t.Fatal(state())
		}
		paused := projection(s).Changed()
		w.on["saved"] = func() {
			synctest.Wait()
			select {
			case <-paused:
			default:
				t.Error("the writer missed the pause")
			}
			expectClaude(t, s, "")
			if state().Code != claude.CodeStartFailed {
				t.Error("pause lost the failure", state())
			}
		}
		leave := s.enter(t.Context())
		got := s.store(t.Context(), writing{change: settings.ChangeClaude(claude.Default())})
		leave()
		synctest.Wait()
		if got.Status != Done || settings.Claude(w.file).Enabled || state().Phase != claude.Off || bridge.opens != 1 {
			t.Fatal(got.Status, state(), bridge.opens)
		}
	})
}
