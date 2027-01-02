package settings

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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

func startClaude(t *testing.T, d *document.Object, store capabilityport.OwnerApprovals) (*Capability, *world) {
	t.Helper()
	w := &world{
		t:    t,
		file: d,
		on:   map[string]func(){},
	}
	s := New(Deps{
		Documents: w,
		History:   w,
		BuildID:   strings.Repeat("c", 64),
		Claude:    NewClaude("owner", store, &atomic.Pointer[Choices]{}),
	})
	outcome(t, s.Initialize(t.Context(), false), Done, "")
	return s, w
}

func expectClaude(t *testing.T, s *Capability, want authority.Commands) {
	t.Helper()
	got := s.Project(rawComputer())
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
	for _, name := range []string{"cut", "quiesce", "lost", "retire", "off", "absent", "missing Store", "failed Store"} {
		t.Run(name, func(t *testing.T) {
			d := withClaude(t, authority.WorkspaceCommands)
			gate := &approvalGate{}
			var store capabilityport.OwnerApprovals = gate
			switch name {
			case "absent":
				d = verified(t)
			case "off":
				d = d.With("connectors.claude.enabled", false)
			case "missing Store":
				store = nil
			case "failed Store":
				gate.fail = true
			}
			s, _ := startClaude(t, d, store)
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
	ready  chan struct{}
	resume chan struct{}
	opens  int
}

func (d *delayedClaude) Revision(context.Context) (connector.StartRevision, error) {
	close(d.ready)
	<-d.resume
	return connector.StartRevision{Lifetime: "root"}, nil
}

func (d *delayedClaude) Open(context.Context, capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	d.opens++
	return capabilityport.Opened{}, &domain.OpenError{}
}

func (d *delayedClaude) Changed() <-chan struct{} {
	return nil
}

func (d *delayedClaude) Acknowledged(context.Context, uint64) (identity.Publication, error) {
	return identity.Publication{}, nil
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
	view, err := grantcap.NewView(grantcap.ViewDeps{
		Store:      store,
		Projection: s,
	})
	if err != nil {
		t.Fatal(err)
	}
	bridge := &delayedClaude{
		ready:  make(chan struct{}),
		resume: make(chan struct{}),
	}
	service := claudesvc.New(claudesvc.Deps{
		Settings:    s,
		View:        view,
		Publication: bridge,
		Lifecycle:   bridge,
		Session:     bridge,
		Timers:      systemTimers{},
		BuildID:     "build",
		NewID:       func() string { return "id" },
	})
	started := make(chan error, 1)
	go func() { started <- service.Reconcile(t.Context(), claudesvc.ReconcileCommand{}) }()
	select {
	case <-bridge.ready:
	case err := <-started:
		t.Fatal("no attempt to open", err)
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
	if err := <-started; err != nil || bridge.opens != 0 {
		t.Fatal("the delayed start opened after invalidation", err, bridge.opens)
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

func TestClaudeIdentity(t *testing.T) {
	s, _ := startClaude(t, withClaude(t, authority.WorkspaceCommands), &approvalGate{})
	expectClaude(t, s, authority.WorkspaceCommands)
	owner := rawComputer()
	computer := rawComputer()
	generation := rawComputer()
	owner.OwnerID = "another"
	computer.ComputerID = folderID
	generation.Generation++
	for _, raw := range []authority.Approval{owner, computer, generation} {
		if got := s.Project(raw); got != nil {
			t.Fatalf("accepted another identity %+v", raw)
		}
	}
}

func TestClaudeConditionalWrite(t *testing.T) {
	for _, refused := range []bool{false, true} {
		s, w := startClaude(t, withClaude(t, authority.WorkspaceCommands), &approvalGate{})
		var want authority.Commands
		written := document.Committed
		if refused {
			w.save = errPort
			want = authority.WorkspaceCommands
			written = document.NotWritten
		}
		seen := false
		w.on["saved"] = func() {
			seen = true
			if s.Project(rawComputer()) != nil {
				t.Error("the reader still sees shell access during the write")
			}
		}
		got := replace(t, s, Replacing{
			Expected:   slotFor(t, s),
			Next:       pending(),
			Invalidate: true,
		})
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
	if !s.choices(s.Current(t.Context())).same(s.deps.Claude.value.Load()) {
		t.Fatal("the projection differs from the floored document")
	}
}
