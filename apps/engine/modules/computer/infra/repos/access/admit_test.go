package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// Real disposable filesystem/state + published Computer contract. Task admission
// and time are controlled fixtures; no provider, production settings or route is
// exercised. Every composite uses ONE already admitted fixed operation lease.
type discoveryNative struct {
	clientport.Workspace
	reads       []string
	inspections []string
	hook        func(kind, path string)
}

func (n *discoveryNative) Read(ctx context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	n.reads = append(n.reads, r.RelativePath)
	if r.Range != nil {
		panic("instruction read is ranged")
	}
	out, err := n.Workspace.Read(ctx, r)
	if n.hook != nil {
		n.hook("read", r.RelativePath)
	}
	return out, err
}
func (n *discoveryNative) Inspect(ctx context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	n.inspections = append(n.inspections, r.Workspace.WorkspaceID+":"+r.RelativePath)
	out, err := n.Workspace.(clientport.Workspace).Inspect(ctx, r)
	if n.hook != nil {
		n.hook("inspect", r.RelativePath)
	}
	return out, err
}
func (n *discoveryNative) List(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
	panic("discovery must inspect the directory without enumerating children")
}

// RevokeApproval writes the revoked state that a saved store may hold: no
// approval, and the seen generation kept.
func (s *Repo) RevokeApproval(ctx context.Context, revision uint64) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return err
	}
	n.Approval = nil
	n.SeenApproval = true
	return s.commit(ctx, n)
}

// leasedReads is what these tests ask of the service under one lease.
type leasedReads interface {
	ReadFile(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error)
	ListEntries(context.Context, workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error)
	BootstrapWorkspace(context.Context, workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error)
	ListWorkspaces(context.Context, workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error)
}

func leasedWorkspace(t *testing.T, f stateFixture, lease capabilityport.ExecutionAccessRepository, n clientport.Workspace) leasedReads {
	t.Helper()
	route := &workspacefixture.Route{
		Files:  n,
		Access: lease,
	}
	s := workspacesvc.New(workspacesvc.Deps{
		Clock: f.clock,
		Route: computerfixture.Route(route.Current),
	})
	return s
}
func bootstrapRequest(directory string) workspacesvc.BootstrapWorkspaceQuery {
	return workspacesvc.BootstrapWorkspaceQuery{
		WorkspaceID:       "work",
		RelativeDirectory: directory,
	}
}
func writeInstruction(t *testing.T, f stateFixture, path, text string) {
	t.Helper()
	full := filepath.Join(f.workspace, path)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestNativeBootstrapNarrowedScopeInstructionsAndMissingAreIndependent(t *testing.T) {
	f := fixtureState(t)
	writeInstruction(t, f, "AGENTS.md", "private ancestor instruction")
	writeInstruction(t, f, "src/AGENTS.md", "root rules")
	writeInstruction(t, f, "src/nested/AGENTS.md", "nested rules")
	if err := os.Mkdir(filepath.Join(f.workspace, "src/nested/leaf"), 0700); err != nil {
		t.Fatal(err)
	}
	f.admission.Workspaces[0].Root = filepath.Join(f.workspace, "src")
	approve(t, f)
	p := admit(t, f)
	tasks := &leaseTasks{binding: &authority.Binding{
		Identity:      f.admission.Identity,
		ParticipantID: p.ParticipantID,
		TurnID:        "trusted-turn",
	}}
	l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{
		Participant: *p,
		Approval:    f.approval,
	}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("nested/leaf"))
	if err != nil || out == nil || !out.Complete || out.Root != filepath.Join(f.workspace, "src") || out.ApprovedRoot.Path != f.workspace {
		t.Fatalf("native bootstrap: %v", err)
	}
	if !slices.Equal(n.reads, []string{"AGENTS.md", "nested/AGENTS.md", "nested/leaf/AGENTS.md", "AGENTS.md", "nested/AGENTS.md", "nested/leaf/AGENTS.md"}) || len(n.inspections) != 2 {
		t.Fatal("native traversal escaped scope")
	}
	if v, ok := out.Instructions[0].(workspacesvc.ReadInstruction); !ok || v.Text != "root rules" {
		t.Fatal("ancestor escaped or contract variant lost")
	}
	if _, ok := out.Instructions[2].(workspacesvc.MissingInstruction); !ok {
		t.Fatal("missing became unavailable")
	}
	// Published DTOs are independent of subsequent native edits and policy copies.
	writeInstruction(t, f, "src/AGENTS.md", "later edit")
	if out.Instructions[0].(workspacesvc.ReadInstruction).Text != "root rules" {
		t.Fatal("published DTO aliases native bytes")
	}
}
func TestNativeBootstrapUnavailableCannotExpandInstructionsOrAuthority(t *testing.T) {
	for _, test := range []struct {
		name    string
		code    string
		prepare func(*testing.T, stateFixture)
	}{
		{"denied", "AUTHORITY_PATH_DENIED", func(_ *testing.T, _ stateFixture) {}},
		{"symlink", "WORKSPACE_PATH_REFUSED", func(t *testing.T, f stateFixture) {
			if err := os.Symlink("README.md", filepath.Join(f.workspace, "AGENTS.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{"binary", "WORKSPACE_NOT_TEXT", func(t *testing.T, f stateFixture) { writeInstruction(t, f, "AGENTS.md", "rules\x00secret") }},
		{"directory", "WORKSPACE_NOT_A_FILE", func(t *testing.T, f stateFixture) {
			if err := os.Mkdir(filepath.Join(f.workspace, "AGENTS.md"), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"large", "WORKSPACE_FILE_TOO_LARGE", func(t *testing.T, f stateFixture) {
			writeInstruction(t, f, "AGENTS.md", strings.Repeat("x", 256*1024+1))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := fixtureState(t)
			test.prepare(t, f)
			if test.name == "denied" {
				f.admission.ExcludedPaths = []authority.Exclusion{{
					WorkspaceID:       "work",
					Path:              filepath.Join(f.workspace, "AGENTS.md"),
					RestrictionSource: authority.OwnerRestrictionSource,
				}}
			}
			approve(t, f)
			p := admit(t, f)
			tasks := &leaseTasks{binding: &authority.Binding{
				Identity:      f.admission.Identity,
				ParticipantID: p.ParticipantID,
				TurnID:        "trusted-turn",
			}}
			l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{
				Participant: *p,
				Approval:    f.approval,
			}, tasks), authority.List)
			out, err := leasedWorkspace(t, f, l, filesystemclient.New(f.home)).BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if err != nil || out == nil || out.Complete {
				t.Fatalf("unavailability: %v", err)
			}
			if v, ok := out.Instructions[0].(workspacesvc.UnavailableInstruction); !ok || v.Code != test.code || v.RelativePath != "AGENTS.md" {
				t.Fatalf("wrong unavailable: %#v", out.Instructions)
			}
		})
	}
}
func TestNativeBootstrapConcurrentInstructionEditDiscardsAllText(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	writeInstruction(t, f, "AGENTS.md", "first rules")
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
	n.hook = func(kind, _ string) {
		if kind == "read" && len(n.reads) == 1 {
			writeInstruction(t, f, "AGENTS.md", "later rules")
		}
	}
	out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.reads) != 2 || len(n.inspections) != 1 {
		t.Fatal("changed native chain disclosed/retried")
	}
	expectContextFailure(t, err, "COMPUTER_INSTRUCTIONS_CHANGED")
}
func TestNativeBootstrapLaterPhaseRevocationAndFixedDeadlineDiscardCollection(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), "main"); err != nil {
				t.Fatal(err)
			}
		}},
		{"approval revoke", "COMPUTER_APPROVAL_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.Generation++
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: status(t, f.store).Revision,
				Approval: a,
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"fixed deadline", "AUTHORITY_EXPIRED", func(_ *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"trusted turn", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "other-turn" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			writeInstruction(t, f, "AGENTS.md", "root")
			writeInstruction(t, f, "nested/AGENTS.md", "nested")
			l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
			n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
			n.hook = func(kind, _ string) {
				if kind == "read" && len(n.reads) == 3 {
					test.change(t, f, tasks)
				}
			}
			out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("nested"))
			if out != nil || len(n.reads) != 3 || len(n.inspections) != 1 {
				t.Fatal("later phase disclosed/reminted/retried")
			}
			expectContextFailure(t, err, test.code)
		})
	}
}
func TestNativeCatalogueOnlyMaterializedScopeIDsAndCurrentPhysicalRoots(t *testing.T) {
	f := fixtureState(t)
	for _, id := range []string{"second", "approval-only"} {
		root := filepath.Join(filepath.Dir(f.workspace), id)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		var st unix.Stat_t
		if err := unix.Stat(root, &st); err != nil {
			t.Fatal(err)
		}
		f.approval.Workspaces = append(f.approval.Workspaces, authority.ApprovedWorkspace{
			WorkspaceID: id,
			Root:        root,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(st.Dev),
				Inode:  fmt.Sprint(st.Ino),
			},
		})
		if id == "second" {
			f.admission.Workspaces = append([]authority.Scope{{
				WorkspaceID: id,
				Root:        root,
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}}, f.admission.Workspaces...)
		}
	}
	approve(t, f)
	p := admit(t, f)
	tasks := &leaseTasks{binding: &authority.Binding{
		Identity:      f.admission.Identity,
		ParticipantID: p.ParticipantID,
		TurnID:        "trusted-turn",
	}}
	l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{
		Participant: *p,
		Approval:    f.approval,
	}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if err != nil || out == nil || len(out.Workspaces) != 2 || out.Workspaces[0].WorkspaceID != "second" || out.Workspaces[1].WorkspaceID != "work" || out.Workspaces[1].Root != f.workspace || out.Workspaces[1].ApprovedRoot.Device != f.approval.Workspaces[0].RootIdentity.Device || !slices.Equal(n.inspections, []string{"second:.", "work:.", "second:.", "work:."}) || len(n.reads) != 0 {
		t.Fatalf("native catalogue: %v", err)
	}
	n.hook = func(kind, _ string) {
		if kind == "inspect" && len(n.inspections) == 8 {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err = leasedWorkspace(t, f, l, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if out != nil || len(n.inspections) != 8 {
		t.Fatal("revoked catalogue disclosed/retried")
	}
	expectContextFailure(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
}

// This wrapper observes phase boundaries BEFORE the real lease gate; it cannot
// manufacture snapshots or change the captured Binding value.
type observedLease struct {
	capabilityport.ExecutionAccessRepository
	calls int
	hook  func(int)
}

func (l *observedLease) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	l.calls++
	if l.hook != nil {
		l.hook(l.calls)
	}
	return l.ExecutionAccessRepository.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       inspect,
	})
}

func TestNativeBootstrapAbsenceDoesNotHideOverallRevocation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
	n.hook = func(kind, _ string) {
		if kind == "read" && len(n.reads) == 2 {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.reads) != 2 || len(n.inspections) != 1 {
		t.Fatal("not_found bypassed final authority")
	}
	expectContextFailure(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
}

// Real disposable authority store + filesystem. The task-owner projection and
// clock are fixtures; these are not real ChatGPT turns or connector reconnects.
type leaseTasks struct {
	mutex       sync.Mutex
	binding     *authority.Binding
	inspections atomic.Int64
}

func (o *leaseTasks) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	o.inspections.Add(1)
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.binding == nil {
		return inspect(nil)
	}
	copy := *o.binding
	return inspect(&copy)
}
func (o *leaseTasks) change(f func(*authority.Binding)) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	f(o.binding)
}
func fixtureLeases(t *testing.T) (stateFixture, connector.ExecutionCeiling, *leaseTasks) {
	t.Helper()
	f := fixtureState(t)
	f.admission.ExpiresAt = f.clock.Now().Add(time.Second)
	approve(t, f)
	p := admit(t, f)
	return f, connector.ExecutionCeiling{
		Participant: *p,
		Approval:    f.approval,
	}, &leaseTasks{binding: &authority.Binding{
		Identity:      f.admission.Identity,
		ParticipantID: p.ParticipantID,
		TurnID:        "trusted-turn-1",
	}}
}
func issuerLeases(t *testing.T, s *Repo, f stateFixture, ceiling connector.ExecutionCeiling, tasks *leaseTasks) *executioncap.Capability {
	t.Helper()
	issuer, err := executioncap.New(s, tasks, f.clock, ceiling)
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}
func admittedLease(t *testing.T, s *executioncap.Capability, kind authority.Capability) capabilityport.Execution {
	t.Helper()
	l, err := s.Admit(context.Background(), kind)
	if err != nil || l == nil {
		t.Fatalf("lease: %v", err)
	}
	return l
}
func leaseRequest() workspacesvc.ReadFileQuery {
	return workspacesvc.ReadFileQuery{
		WorkspaceID:  "work",
		RelativePath: "README.md",
	}
}
func nativeLeaseRead(t *testing.T, f stateFixture, l capabilityport.Execution) {
	t.Helper()
	out, err := leasedWorkspace(t, f, l, filesystemclient.New(f.home)).ReadFile(context.Background(), leaseRequest())
	if err != nil || out == nil || out.Text != "disposable Brain/code read\n" {
		t.Fatalf("native renewed read: %v", err)
	}
}
func TestNativeReadAcrossOuterExpiryNewTrustedTurnAndReconnect(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	before, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	first := admittedLease(t, issuer, authority.Read)
	// Real IO completes after the old outer grant TTL, within this fixed lease.
	f.clock.ms.Add(2000)
	nativeLeaseRead(t, f, first)
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	nativeLeaseRead(t, f, admittedLease(t, issuer, authority.Read))
	// A new issuer models reconnect without renewing an already admitted lease.
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	third := admittedLease(t, issuer, authority.Read)
	nativeLeaseRead(t, f, third)
	listLease := admittedLease(t, issuer, authority.List)
	listing, err := leasedWorkspace(t, f, listLease, filesystemclient.New(f.home)).ListEntries(context.Background(), workspacesvc.ListEntriesQuery{
		WorkspaceID:  "work",
		RelativePath: ".",
	})
	if err != nil || listing == nil || len(listing.Entries) != 1 || listing.Entries[0] != "README.md" {
		t.Fatalf("renewed native list: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("renewal published new authority state")
	}
}

type leaseNative struct {
	clientport.Workspace
	hook  func()
	reads int
}

func (n *leaseNative) Read(ctx context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	n.reads++
	out, err := n.Workspace.Read(ctx, r)
	if n.hook != nil {
		n.hook()
	}
	return out, err
}

func TestNativeGenerationAndLineageTombstonesCannotBeRenewed(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	child, err := seedChild(context.Background(), f.store, "main", authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{
		ParticipantID:     "child",
		Role:              authority.Agent,
		MutationOwnership: authority.NoOwnership,
	}})
	if err != nil {
		t.Fatal(err)
	}
	ceiling.Participant = *child
	tasks.binding.ParticipantID = "child"
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	l := admittedLease(t, issuer, authority.Read)
	if err = f.store.RevokeParticipant(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	failCode(t, l.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
		ParticipantID: "child",
		Inspect:       func(authority.Snapshot) error { return nil },
	}), "COMPUTER_PARTICIPANT_NOT_FOUND")
	s := restored(t, f)
	out, err := issuerLeases(t, s, f, ceiling, tasks).Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("lineage tombstone renewed")
	}
	failCode(t, err, "COMPUTER_PARTICIPANT_NOT_FOUND")
	if err = s.RevokeApproval(context.Background(), status(t, s).Revision); err != nil {
		t.Fatal(err)
	}
	failCode(t, s.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, s).Revision,
		Approval: f.approval,
	}), "AUTHORITY_COMPUTER_MISMATCH")
}

func TestNativeQualificationRefusesBeforeTrustedTaskInspection(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	if err := os.Chmod(filepath.Join(f.root, stateName), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := issuer.Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("unsafe file produced authority")
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if tasks.inspections.Load() != 0 {
		t.Fatal("native file qualification ran after entering task gate")
	}
}

// Real disposable authority persistence, not an installed empty-catalogue or
// external connector witness. The Desktop producer remains separately gated.
func emptyStateFixture(t *testing.T) stateFixture {
	f := fixtureState(t)
	f.approval.Workspaces = nil
	f.approval.Capabilities = nil
	f.admission.Workspaces = nil
	f.admission.Capabilities = nil
	return f
}

// Disposable native state + filesystem + published in-process contract. The
// trusted Task projection and clock are symbolic; no live route is exercised.
type contextNative struct {
	clientport.Workspace
	hook        func()
	inspections int
	request     clientport.ListParams
}

func (n *contextNative) Inspect(ctx context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	n.inspections++
	n.request = r
	out, err := n.Workspace.Inspect(ctx, r)
	if n.hook != nil {
		n.hook()
	}
	return out, err
}
func expectContextFailure(t *testing.T, err error, code string) {
	t.Helper()
	var f *domain.WorkspaceFailure
	if !errors.As(workspace.Disclosed(err), &f) || f.Code != code || f.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
func nativeContext(t *testing.T, f stateFixture, l capabilityport.Execution) {
	t.Helper()
	out, err := leasedWorkspace(t, f, l, filesystemclient.New(f.home)).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if err != nil || out == nil || len(out.Workspaces) != 1 {
		t.Fatalf("renewed native context: %v", err)
	}
	entry := out.Workspaces[0]
	if entry.Root != f.workspace || entry.ApprovedRoot.Path != f.workspace || entry.ApprovedRoot.Device != f.approval.Workspaces[0].RootIdentity.Device || entry.ApprovedRoot.Inode != f.approval.Workspaces[0].RootIdentity.Inode {
		t.Fatalf("renewed native context: %+v", entry)
	}
}

func TestNativeContextAcrossOuterExpiryNewTurnReconnectAndColdRestart(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	first := admittedLease(t, issuer, authority.List)
	f.clock.ms.Add(2000)
	nativeContext(t, f, first)
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	n := &contextNative{Workspace: filesystemclient.New(f.home)}
	out, err := leasedWorkspace(t, f, first, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if out != nil || n.inspections != 0 {
		t.Fatal("old turn context reached native IO")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	nativeContext(t, f, second)
	store := restored(t, f)
	out, err = leasedWorkspace(t, f, second, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if out != nil || n.inspections != 0 {
		t.Fatal("closed owner served cached context")
	}
	expectContextFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	issuer = issuerLeases(t, store, f, ceiling, tasks)
	nativeContext(t, f, admittedLease(t, issuer, authority.List))
}

func TestNativeContextMissingTaskProofCannotAdmitAnOperation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer, err := executioncap.New(f.store, nil, f.clock, ceiling)
	if issuer != nil {
		t.Fatal("missing projection received issuer")
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	tasks.binding = nil
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	l, err := issuer.Admit(context.Background(), authority.List)
	if l != nil {
		t.Fatal("missing trusted task received context lease")
	}
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}

func TestNativeContextUsesNarrowedScopeRootAndDoesNotInspectAncestors(t *testing.T) {
	f := fixtureState(t)
	if err := os.MkdirAll(filepath.Join(f.workspace, "src", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.workspace, "AGENTS.md"), []byte("private ancestor rules"), 0600); err != nil {
		t.Fatal(err)
	}
	f.admission.Workspaces[0].Root = filepath.Join(f.workspace, "src")
	approve(t, f)
	p := admit(t, f)
	tasks := &leaseTasks{binding: &authority.Binding{
		Identity:      f.admission.Identity,
		ParticipantID: p.ParticipantID,
		TurnID:        "trusted-turn",
	}}
	ceiling := connector.ExecutionCeiling{
		Participant: *p,
		Approval:    f.approval,
	}
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	n := &contextNative{Workspace: filesystemclient.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("nested"))
	if err != nil || out == nil || out.Root != filepath.Join(f.workspace, "src") || out.ApprovedRoot.Path != f.workspace || n.request.Workspace.Root != out.Root || n.request.RelativePath != "nested" {
		t.Fatalf("narrowed context: %v", err)
	}
}

func TestNativeContextKeepsObservedBindingOutOfPublishedList(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	out, err := leasedWorkspace(t, f, l, filesystemclient.New(f.home)).ListEntries(context.Background(), workspacesvc.ListEntriesQuery{
		WorkspaceID:  "work",
		RelativePath: ".",
	})
	if err != nil || out == nil {
		t.Fatalf("published list: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{f.workspace, "Binding", "ApprovedRoot", "Device", "Inode"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("internal native binding escaped through published List DTO")
		}
	}
}

func TestNativeConnectorJournalUnknownCommitNeverReturnsOriginal(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.faults.SyncDirectory = func(int) error { calls++; return unix.EIO }
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if !fault.OutcomeUnknown(err) || out.OriginalPublished || calls != 1 || failure.Of(err) != failure.Unknown {
		t.Fatal("unknown publication accepted", out, err, calls)
	}
	if out, err = r.PublishConnector(context.Background(), connectorInput(f)); err == nil || out.OriginalPublished || calls != 1 {
		t.Fatal("poisoned store replayed", out, err, calls)
	}
}

// Admit committed the participant; a failed readback cannot undo it, so the
// publication is unknown, not a refusal, and the readback cause stays reachable.
func TestNativeConnectorJournalReadbackFailureAfterAdmitIsUnknown(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The store gate never reads ctx again once it holds the committed bytes, so
	// the cancel lands exactly between Admit's success and the readback.
	f.faults.SyncDirectory = func(fd int) error { cancel(); return unix.Fsync(fd) }
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(ctx, connectorInput(f))
	if err == nil || out.OriginalPublished {
		t.Fatal("failed readback reported an original publication", out, err)
	}
	if failure.Of(err) != failure.Unknown {
		t.Fatal("failed readback after a committed Admit is not unknown", err)
	}
	var first *domain.AuthorityFailure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Retry != "never" {
		t.Fatal("missing publication code", err)
	}
	reached := hasFailureCode(err, "WORKSPACE_REQUEST_CANCELLED")
	if !reached {
		t.Fatal("readback cause is no longer reachable", err)
	}
	if status(t, f.store).Revision != before+1 || snapshot(t, f.store, f.participant.ParticipantID).Participant == nil {
		t.Fatal("participant was not committed")
	}
}

// hasFailureCode walks every branch of err for an authority failure with code.
func hasFailureCode(err error, code string) bool {
	if f, ok := err.(*domain.AuthorityFailure); ok && f.Code == code {
		return true
	}
	switch wrapped := err.(type) {
	case interface {
		Unwrap() []error
	}:
		for _, cause := range wrapped.Unwrap() {
			if hasFailureCode(cause, code) {
				return true
			}
		}
	case interface {
		Unwrap() error
	}:
		return hasFailureCode(wrapped.Unwrap(), code)
	}
	return false
}

// A clean Admit refusal proves nothing was committed: it stays a refusal.
func TestNativeConnectorJournalCleanAdmitRefusalStaysRefused(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("full store published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if failure.Of(err) != failure.Refused || fault.OutcomeUnknown(err) {
		t.Fatal("clean Admit refusal became unknown", err)
	}
}

func TestNativeConnectorJournalChangedApprovalRefusesBeforePublication(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	input := connectorInput(f)
	input.Approval.Workspaces = append([]authority.ApprovedWorkspace(nil), input.Approval.Workspaces...)
	input.Approval.Workspaces[0].Root = "/other"
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), input)
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("changed seal published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if failure.Of(err) != failure.Refused {
		t.Fatal("pre-publication refusal stopped being a clean refusal", err)
	}
}

func TestNativeConnectorJournalWrongProfileRefusesBeforePublication(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	input := connectorInput(f)
	input.Host.ProfileID = "different-profile"
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), input)
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("wrong profile published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if failure.Of(err) != failure.Refused {
		t.Fatal("pre-publication refusal stopped being a clean refusal", err)
	}
}

// fill admits participants until the store holds its write bound of them, all
// by this holder and none revoked: nothing of it is provably gone.
func fill(t *testing.T, f stateFixture) {
	t.Helper()
	for i := range document.MaxParticipants {
		admission, member := f.admission, f.participant
		admission.AuthorityID, member.ParticipantID = fmt.Sprintf("authority-%d", i), fmt.Sprintf("participant-%d", i)
		if _, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
			Revision:    status(t, f.store).Revision,
			Admission:   admission,
			Participant: member,
		}); err != nil {
			t.Fatal(i, err)
		}
	}
}

// longApproval is the fixture's approval over count folders whose paths are
// about length bytes, with the admission of all of them.
func longApproval(f stateFixture, generation uint64, count int, length func(int) int) (authority.Approval, authority.Admission) {
	approval, admission := f.approval, f.admission
	approval.Generation, admission.ComputerGeneration = generation, generation
	approval.Workspaces, admission.Policy.Workspaces = nil, nil
	for i := range count {
		root := fmt.Sprintf("/w%02d", i)
		for len(root) < length(i) {
			root += "/" + strings.Repeat("r", 200)
		}
		id := fmt.Sprintf("work-%d", i)
		approval.Workspaces = append(approval.Workspaces, authority.ApprovedWorkspace{
			WorkspaceID: id,
			Root:        root,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  fmt.Sprint(i + 1),
			},
		})
		admission.Policy.Workspaces = append(admission.Policy.Workspaces, authority.Scope{
			WorkspaceID: id,
			Root:        root,
			Mode:        authority.Subtree,
			Access:      authority.ReadAccess,
		})
	}
	return approval, admission
}

// twoApprovals are sixteen folders, then those and sixteen more with longer
// paths: more than one member of the first weighs.
func twoApprovals(f stateFixture) (approval authority.Approval, admission authority.Admission, larger authority.Approval, later authority.Admission) {
	approval, admission = longApproval(f, f.approval.Generation, 16, func(int) int { return 1000 })
	larger, later = longApproval(f, approval.Generation+1, 32, func(i int) int {
		if i < 16 {
			return 1000
		}
		return 4000
	})
	return approval, admission, larger, later
}

func admitAs(f stateFixture, t *testing.T, admission authority.Admission, i int) error {
	t.Helper()
	input, member := admission, f.participant
	input.AuthorityID, member.ParticipantID = fmt.Sprintf("authority-%d", i), fmt.Sprintf("participant-%d", i)
	_, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    status(t, f.store).Revision,
		Admission:   input,
		Participant: member,
	})
	return err
}

// Many folders reach the byte bound long before the 256 places. There too the
// gone ones make room, for an admission and for a larger approval of the owner,
// and nothing of the running holder is removed for either.
func TestNativeStoreMakesRoomAtTheByteBound(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, later := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: approval,
	}); err != nil {
		t.Fatal(err)
	}
	admit := func(i int) error { return admitAs(f, t, admission, i) }
	unchanged := func(write func() error) {
		t.Helper()
		before, err := os.ReadFile(filepath.Join(f.root, stateName))
		if err != nil {
			t.Fatal(err)
		}
		failCode(t, write(), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
		if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(before, after) {
			t.Fatal("a refused write changed the state", err)
		}
	}
	update := func() error {
		return f.store.UpdateApproval(ctx, repoport.ApprovalParams{
			Revision: status(t, f.store).Revision,
			Approval: larger,
		})
	}

	held := 0
	for held < document.MaxParticipants && admit(held) == nil {
		held++
	}
	if held < 8 || held >= document.MaxParticipants {
		t.Fatal("not the byte bound", held)
	}
	unchanged(func() error { return admit(held) })
	unchanged(update)

	// One revoked member gives room for one more.
	if err := f.store.RevokeParticipant(ctx, "participant-0"); err != nil {
		t.Fatal(err)
	}
	if err := admit(held); err != nil {
		t.Fatal("refused while a revoked member holds the room", err)
	}
	if len(f.store.current.Participants) != held {
		t.Fatal("the revoked member stayed", len(f.store.current.Participants))
	}
	// Six revoked members give room for the larger approval.
	unchanged(update)
	for i := 1; i <= 6; i++ {
		if err := f.store.RevokeParticipant(ctx, fmt.Sprintf("participant-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := update(); err != nil {
		t.Fatal("the approval is refused while revoked members hold the room", err)
	}
	if got := len(f.store.current.Participants); got != held-6 {
		t.Fatal("removed a member of this holder", got, held)
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}

	// The next holder's admissions find the earlier members gone.
	reopen(t, &f)
	admission = later
	next := held + 1
	for next <= document.MaxParticipants && admit(next) == nil {
		next++
	}
	if next > document.MaxParticipants || len(f.store.current.Participants) == 0 {
		t.Fatal("not the byte bound", next, len(f.store.current.Participants))
	}
	reopen(t, &f)
	if err := admit(document.MaxParticipants + 1); err != nil {
		t.Fatal("refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 1 {
		t.Fatal("gone members stayed", len(f.store.current.Participants))
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// lapsing ends a write's context once the write has read the time, which is
// after it has decided what to write.
type lapsing struct {
	clock.Clock
	end context.CancelFunc
}

func (l lapsing) Now() time.Time {
	l.end()
	return l.Clock.Now()
}

// Room is made by lineage, and a write that is refused after it made room
// removes nothing.
func TestNativeStoreRoomByLineageAndAfterARefusedWrite(t *testing.T) {
	ctx := context.Background()
	child := func(t *testing.T, f stateFixture, parent, id string) error {
		t.Helper()
		_, err := seedChild(ctx, f.store, parent, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{
			ParticipantID:     id,
			Role:              authority.Agent,
			MutationOwnership: authority.NoOwnership,
		}})
		return err
	}
	admit := func(t *testing.T, f stateFixture, id string) error {
		t.Helper()
		admission, identity := f.admission, f.participant
		admission.AuthorityID, identity.ParticipantID = "authority-"+id, id
		_, err := f.store.Admit(ctx, repoport.AdmitParticipantParams{
			Revision:    status(t, f.store).Revision,
			Admission:   admission,
			Participant: identity,
		})
		return err
	}
	revoke := func(t *testing.T, f stateFixture, id string) {
		t.Helper()
		if err := f.store.RevokeParticipant(ctx, id); err != nil {
			t.Fatal(id, err)
		}
	}
	// full fills the places that the named participants leave free.
	full := func(t *testing.T, f stateFixture) {
		t.Helper()
		for i := 0; len(f.store.current.Participants) < document.MaxParticipants; i++ {
			if err := admit(t, f, fmt.Sprintf("filler-%d", i)); err != nil {
				t.Fatal(i, err)
			}
		}
	}
	saved := func(f stateFixture, ids ...string) (found []string) {
		for _, id := range ids {
			if _, ok := f.store.current.Participants[id]; ok {
				found = append(found, id)
			}
		}
		return found
	}
	for name, run := range map[string]func(*testing.T, stateFixture){
		"a removed child is not admitted again, a live sibling stays": func(t *testing.T, f stateFixture) {
			for _, write := range []error{admit(t, f, "parent"), child(t, f, "parent", "gone"), child(t, f, "gone", "grandchild"), child(t, f, "parent", "sibling")} {
				if write != nil {
					t.Fatal(write)
				}
			}
			revoke(t, f, "gone")
			full(t, f)
			if err := admit(t, f, "next"); err != nil {
				t.Fatal("refused while a revoked subtree holds places", err)
			}
			if got := saved(f, "parent", "gone", "grandchild", "sibling", "next"); !slices.Equal(got, []string{"parent", "sibling", "next"}) {
				t.Fatal("removed by lineage", got)
			}
			failCode(t, admit(t, f, "gone"), "AUTHORITY_TASK_MISMATCH")
		},
		"a write refused after it made room": func(t *testing.T, f stateFixture) {
			full(t, f)
			revoke(t, f, "filler-1")
			before, err := os.ReadFile(filepath.Join(f.root, stateName))
			if err != nil {
				t.Fatal(err)
			}
			cancelled, cancel := context.WithCancel(ctx)
			defer cancel()
			now, revision := f.store.clock, status(t, f.store).Revision
			f.store.clock = lapsing{now, cancel}
			admission, identity := f.admission, f.participant
			identity.ParticipantID = "next"
			_, err = f.store.Admit(cancelled, repoport.AdmitParticipantParams{
				Revision:    revision,
				Admission:   admission,
				Participant: identity,
			})
			failCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
			f.store.clock = now
			if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(before, after) || len(saved(f, "filler-1", "next")) != 1 {
				t.Fatal("a refused write changed the state", err)
			}
			// The one it would have removed is still saved and answers as such.
			revoke(t, f, "filler-1")
			failCode(t, admit(t, f, "filler-1"), "AUTHORITY_TASK_MISMATCH")
			if err := admit(t, f, "next"); err != nil || !slices.Equal(saved(f, "filler-1", "next"), []string{"next"}) {
				t.Fatal("the next write", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			run(t, f)
			if err := predecessorAcceptsState(f.root, testBinding); err != nil {
				t.Fatal("predecessor refused", err)
			}
		})
	}
}

// The owner's ChatGPT connects every day, far longer than the store has places:
// after a clean quit, which revokes, and after a force quit, which leaves the
// participant saved as live with no holder.
func TestNativeConnectorConnectsForMoreSessionsThanTheStoreHolds(t *testing.T) {
	for name, quits := range map[string]func(day int) bool{
		"clean quits":     func(int) bool { return true },
		"force quits":     func(int) bool { return false },
		"both":            func(day int) bool { return day%3 == 0 },
		"one holder only": nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			f.approval.ExpiresAt = f.clock.Now().Add(1000 * 24 * time.Hour)
			approve(t, f)
			ctx := context.Background()
			for day := range document.MaxParticipants + 40 {
				if quits != nil {
					reopen(t, &f)
					f.clock.ms.Add((24 * time.Hour).Milliseconds())
				}
				r, err := newGrant(f)
				if err != nil {
					t.Fatal(err)
				}
				input := connectorInput(f)
				input.Participant.ParticipantID = fmt.Sprintf("connector-%d", day)
				input.Admission.AuthorityID = fmt.Sprintf("authority-%d", day)
				input.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Minute)
				if _, err = r.PublishConnector(ctx, input); err != nil {
					t.Fatal("refused on day", day, err)
				}
				if quits == nil || quits(day) {
					if err = r.WithdrawConnector(ctx, input.Participant.ParticipantID); err != nil {
						t.Fatal(day, err)
					}
				}
			}
			if len(f.store.current.Participants) > document.MaxParticipants {
				t.Fatal(len(f.store.current.Participants))
			}
			if err := predecessorAcceptsState(f.root, testBinding); err != nil {
				t.Fatal("predecessor refused", err)
			}
			reopen(t, &f)
		})
	}
}

// Making room keeps what this holder works with: what it admitted, and the
// earlier participant that a child of it descends from or that it answered for again.
func TestNativeStoreMakingRoomKeepsWhatTheHolderWorksWith(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	reopen(t, &f)
	ctx, store := context.Background(), f.store
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-7", "participant-7"
	if _, err := store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   admission,
		Participant: member,
	}); err != nil {
		t.Fatal("an identical admission is observed", err)
	}
	// This one passes the bound: the earlier holder's participants go.
	child := authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{
		ParticipantID:     "child",
		Role:              authority.Agent,
		MutationOwnership: authority.NoOwnership,
	}}
	if _, err := seedChild(ctx, store, "participant-3", child); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"participant-3", "participant-7", "child"} {
		if snapshot(t, store, id).Participant == nil {
			t.Fatal("removed a participant in use:", id)
		}
	}
	if len(store.current.Participants) != 3 {
		t.Fatal("participants left", len(store.current.Participants))
	}
	reopen(t, &f)
	if snapshot(t, f.store, "child").Participant == nil {
		t.Fatal("the saved lineage does not open")
	}
}

// seedChild saves a participant that descends from parent, as a store holds one
// that an earlier version delegated.
func seedChild(ctx context.Context, s *Repo, parent string, input authority.Delegation) (*authority.Participant, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, s.current.Revision)
	if err != nil {
		return nil, err
	}
	p, err := authority.Delegate(n.Participants[parent].Value, input)
	if err != nil {
		return nil, err
	}
	if err = s.insert(&n, *p); err != nil {
		return nil, err
	}
	if err = s.commit(ctx, n); err != nil {
		return nil, err
	}
	return p, nil
}
