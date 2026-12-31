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

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"golang.org/x/sys/unix"
)

// Real disposable filesystem/state + published Computer contract. Task admission
// and time are controlled fixtures; no provider, production settings or route is
// exercised. Every composite uses ONE already admitted fixed operation lease.
type discoveryNative struct {
	client.Workspace
	reads, inspections []string
	hook               func(kind, path string)
}

func (n *discoveryNative) Read(ctx context.Context, r client.ReadRequest) (*client.ReadResponse, error) {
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
func (n *discoveryNative) Inspect(ctx context.Context, r client.ListRequest) (*client.DirectoryBinding, error) {
	n.inspections = append(n.inspections, r.Workspace.WorkspaceID+":"+r.RelativePath)
	out, err := n.Workspace.(client.Workspace).Inspect(ctx, r)
	if n.hook != nil {
		n.hook("inspect", r.RelativePath)
	}
	return out, err
}
func (n *discoveryNative) List(context.Context, client.ListRequest) (*client.ListResponse, error) {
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
	Read(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)
	List(context.Context, workspacesvc.ListQuery) (*workspacesvc.ListResult, error)
	Bootstrap(context.Context, workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error)
	Catalogue(context.Context, workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error)
}

func leasedWorkspace(t *testing.T, f stateFixture, lease capability.ExecutionAccessRepository, n client.Workspace) leasedReads {
	t.Helper()
	s, err := workspacesvc.For(workspacesvc.New(workspacesvc.Deps{Workspace: n, Clock: f.clock}), lease)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func bootstrapRequest(directory string) workspacesvc.BootstrapQuery {
	return workspacesvc.BootstrapQuery{WorkspaceID: "work", RelativeDirectory: directory}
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
	tasks := &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn"}}
	l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("nested/leaf"))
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
		name, code string
		prepare    func(*testing.T, stateFixture)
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
				f.admission.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: filepath.Join(f.workspace, "AGENTS.md"), RestrictionSource: authority.OwnerRestrictionSource}}
			}
			approve(t, f)
			p := admit(t, f)
			tasks := &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn"}}
			l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
			out, err := leasedWorkspace(t, f, l, filesystem.New(f.home)).Bootstrap(context.Background(), bootstrapRequest("."))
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
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	n.hook = func(kind, _ string) {
		if kind == "read" && len(n.reads) == 1 {
			writeInstruction(t, f, "AGENTS.md", "later rules")
		}
	}
	out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.reads) != 2 || len(n.inspections) != 1 {
		t.Fatal("changed native chain disclosed/retried")
	}
	expectContextFailure(t, err, "COMPUTER_INSTRUCTIONS_CHANGED")
}
func TestNativeBootstrapLaterPhaseRevocationAndFixedDeadlineDiscardCollection(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), status(t, f.store).Revision, "main"); err != nil {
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
			if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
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
			n := &discoveryNative{Workspace: filesystem.New(f.home)}
			n.hook = func(kind, _ string) {
				if kind == "read" && len(n.reads) == 3 {
					test.change(t, f, tasks)
				}
			}
			out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("nested"))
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
		f.approval.Workspaces = append(f.approval.Workspaces, authority.ApprovedWorkspace{WorkspaceID: id, Root: root, Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: fmt.Sprint(st.Dev), Inode: fmt.Sprint(st.Ino)}})
		if id == "second" {
			f.admission.Workspaces = append([]authority.Scope{{WorkspaceID: id, Root: root, Mode: authority.Subtree, Access: authority.ReadAccess}}, f.admission.Workspaces...)
		}
	}
	approve(t, f)
	p := admit(t, f)
	tasks := &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn"}}
	l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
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
	out, err = leasedWorkspace(t, f, l, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
	if out != nil || len(n.inspections) != 8 {
		t.Fatal("revoked catalogue disclosed/retried")
	}
	expectContextFailure(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
}
func TestNativeDiscoveryAcrossOuterExpiryFreshTurnReconnectAndColdRestore(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	writeInstruction(t, f, "AGENTS.md", "native rules")
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	first := admittedLease(t, issuer, authority.List)
	f.clock.ms.Add(2000)
	for _, l := range []*execution.Lease{first, admittedLease(t, issuer, authority.List)} {
		contract := leasedWorkspace(t, f, l, filesystem.New(f.home))
		if out, err := contract.Bootstrap(context.Background(), bootstrapRequest(".")); err != nil || out == nil || !out.Complete {
			t.Fatalf("outer expiry bootstrap: %v", err)
		}
		if out, err := contract.Catalogue(context.Background(), workspacesvc.CatalogueQuery{}); err != nil || out == nil {
			t.Fatalf("outer expiry catalogue: %v", err)
		}
	}
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := leasedWorkspace(t, f, first, n).Bootstrap(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.inspections) != 0 {
		t.Fatal("old turn entered native")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	// Reconnect and cold restore create new issuers from the SAME seal and
	// current trusted Task projection. They do not renew the old execution.
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	if out, err := leasedWorkspace(t, f, second, n).Bootstrap(context.Background(), bootstrapRequest(".")); err != nil || out == nil {
		t.Fatalf("fresh trusted turn: %v", err)
	}
	store := restored(t, f)
	old, err := leasedWorkspace(t, f, second, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
	if old != nil {
		t.Fatal("closed owner served cached collection")
	}
	expectContextFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	third := admittedLease(t, issuerLeases(t, store, f, ceiling, tasks), authority.List)
	if out, err := leasedWorkspace(t, f, third, n).Bootstrap(context.Background(), bootstrapRequest(".")); err != nil || out == nil {
		t.Fatalf("cold restored bootstrap: %v", err)
	}
}

// This wrapper observes phase boundaries BEFORE the real lease gate; it cannot
// manufacture snapshots or change the captured Binding value.
type observedLease struct {
	capability.ExecutionAccessRepository
	calls int
	hook  func(int)
}

func (l *observedLease) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
	l.calls++
	if l.hook != nil {
		l.hook(l.calls)
	}
	return l.ExecutionAccessRepository.WithSnapshot(ctx, id, inspect)
}
func TestNativeEmptyCatalogueFinalGateCannotBeSkipped(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"none", "", func(_ *testing.T, _ stateFixture, _ *leaseTasks) {}},
		{"deadline", "AUTHORITY_EXPIRED", func(_ *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), status(t, f.store).Revision, "main"); err != nil {
				t.Fatal(err)
			}
		}},
		{"turn", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "other" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := fixtureState(t)
			f.admission.Workspaces[0].Mode = authority.Exact
			f.admission.Workspaces[0].Paths = []string{filepath.Join(f.workspace, "README.md")}
			f.admission.Capabilities = []authority.Capability{authority.Read}
			approve(t, f)
			p := admit(t, f)
			tasks := &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn"}}
			l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.Read)
			observed := &observedLease{ExecutionAccessRepository: l, hook: func(calls int) {
				if calls == 2 {
					test.change(t, f, tasks)
				}
			}}
			n := &discoveryNative{Workspace: filesystem.New(f.home)}
			out, err := leasedWorkspace(t, f, observed, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
			if len(n.reads) != 0 || len(n.inspections) != 0 || observed.calls != 2 {
				t.Fatal("empty catalogue used IO or skipped final gate")
			}
			if test.code == "" {
				if err != nil || out == nil || out.Workspaces == nil || len(out.Workspaces) != 0 {
					t.Fatal("explicit empty result lost")
				}
			} else {
				if out != nil {
					t.Fatal("stale empty collection published")
				}
				expectContextFailure(t, err, test.code)
			}
		})
	}
}
func TestNativeBootstrapAbsenceDoesNotHideOverallRevocation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	n.hook = func(kind, _ string) {
		if kind == "read" && len(n.reads) == 2 {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.reads) != 2 || len(n.inspections) != 1 {
		t.Fatal("not_found bypassed final authority")
	}
	expectContextFailure(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
}
func TestNativeBootstrapRootReplacementAndShortenedApprovalRefuseNextPhase(t *testing.T) {
	for _, kind := range []string{"root replacement", "identical root replacement", "approval expiry"} {
		t.Run(kind, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			writeInstruction(t, f, "AGENTS.md", "rules")
			l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
			n := &discoveryNative{Workspace: filesystem.New(f.home)}
			n.hook = func(verb, _ string) {
				if verb == "read" && len(n.reads) == 1 {
					if kind != "approval expiry" {
						if err := os.Rename(f.workspace, f.workspace+"-replaced"); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(f.workspace, 0700); err != nil {
							t.Fatal(err)
						}
						if kind == "identical root replacement" {
							// Same instruction bytes in a different directory:
							// only the held physical identity can tell them apart.
							writeInstruction(t, f, "AGENTS.md", "rules")
						}
					} else {
						a := f.approval.Clone()
						a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
						if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
							t.Fatal(err)
						}
						f.clock.ms.Add(2)
					}
				}
			}
			out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("."))
			if out != nil {
				t.Fatal("stale chain disclosed")
			}
			code := map[string]string{
				"root replacement":           "COMPUTER_INSTRUCTIONS_CHANGED",
				"identical root replacement": "COMPUTER_WORKSPACE_CONTEXT_CHANGED",
				"approval expiry":            "AUTHORITY_EXPIRED",
			}[kind]
			expectContextFailure(t, err, code)
		})
	}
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
	return f, connector.ExecutionCeiling{Participant: *p, Approval: f.approval}, &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn-1"}}
}
func issuerLeases(t *testing.T, s *Repo, f stateFixture, ceiling connector.ExecutionCeiling, tasks *leaseTasks) *execution.Capability {
	t.Helper()
	issuer, err := execution.New(s, tasks, f.clock, ceiling)
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}
func admittedLease(t *testing.T, s *execution.Capability, kind authority.Capability) *execution.Lease {
	t.Helper()
	l, err := s.Admit(context.Background(), kind)
	if err != nil || l == nil {
		t.Fatalf("lease: %v", err)
	}
	return l.(*execution.Lease)
}
func leaseRequest() workspacesvc.ReadQuery {
	return workspacesvc.ReadQuery{WorkspaceID: "work", RelativePath: "README.md"}
}
func nativeLeaseRead(t *testing.T, f stateFixture, l *execution.Lease) {
	t.Helper()
	out, err := leasedWorkspace(t, f, l, filesystem.New(f.home)).Read(context.Background(), leaseRequest())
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
	listing, err := leasedWorkspace(t, f, listLease, filesystem.New(f.home)).List(context.Background(), workspacesvc.ListQuery{WorkspaceID: "work", RelativePath: "."})
	if err != nil || listing == nil || len(listing.Entries) != 1 || listing.Entries[0] != "README.md" {
		t.Fatalf("renewed native list: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("renewal published new authority state")
	}
}
func TestNativeColdRestartNeedsCurrentTaskProofAndDoesNotReviveOldLease(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	first := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.Read)
	s := restored(t, f)
	f.clock.ms.Add(2000)
	failCode(t, first.WithSnapshot(context.Background(), "main", func(authority.Snapshot) error { return nil }), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	issuer := issuerLeases(t, s, f, ceiling, tasks)
	nativeLeaseRead(t, f, admittedLease(t, issuer, authority.Read))
	tasks.binding = nil
	out, err := issuer.Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("restart manufactured admission proof")
	}
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}

type leaseNative struct {
	client.Workspace
	hook  func()
	reads int
}

func (n *leaseNative) Read(ctx context.Context, r client.ReadRequest) (*client.ReadResponse, error) {
	n.reads++
	out, err := n.Workspace.Read(ctx, r)
	if n.hook != nil {
		n.hook()
	}
	return out, err
}
func TestNativeLeaseCurrentChangesDefeatDisclosureAndSurviveRestart(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), status(t, f.store).Revision, "main"); err != nil {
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
			if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner expiry", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
			if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
				t.Fatal(err)
			}
			f.clock.ms.Add(2)
		}},
		{"lease deadline", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"trusted turn", "AUTHORITY_TASK_MISMATCH", func(t *testing.T, f stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "different" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			issuer := issuerLeases(t, f.store, f, ceiling, tasks)
			l := admittedLease(t, issuer, authority.Read)
			n := &leaseNative{Workspace: filesystem.New(f.home), hook: func() { test.change(t, f, tasks) }}
			out, err := leasedWorkspace(t, f, l, n).Read(context.Background(), leaseRequest())
			if out != nil || n.reads != 1 {
				t.Fatal("disclosed/replayed")
			}
			failCode(t, err, test.code)
			s := restored(t, f)
			again := issuerLeases(t, s, f, ceiling, tasks)
			fresh, err := again.Admit(context.Background(), authority.Read)
			if test.name == "lease deadline" || test.name == "trusted turn" {
				if err != nil || fresh == nil {
					t.Fatal(err)
				}
				nativeLeaseRead(t, f, fresh.(*execution.Lease))
			} else {
				if fresh != nil {
					t.Fatal("revoked/expired authority restored")
				}
				failCode(t, err, test.code)
			}
		})
	}
}
func TestNativeGenerationAndLineageTombstonesCannotBeRenewed(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	child, err := f.store.Delegate(context.Background(), status(t, f.store).Revision, "main", authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Agent, MutationOwnership: authority.NoOwnership}})
	if err != nil {
		t.Fatal(err)
	}
	ceiling.Participant = *child
	tasks.binding.ParticipantID = "child"
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	l := admittedLease(t, issuer, authority.Read)
	if err = f.store.RevokeParticipant(context.Background(), status(t, f.store).Revision, "main"); err != nil {
		t.Fatal(err)
	}
	failCode(t, l.WithSnapshot(context.Background(), "child", func(authority.Snapshot) error { return nil }), "COMPUTER_PARTICIPANT_NOT_FOUND")
	s := restored(t, f)
	out, err := issuerLeases(t, s, f, ceiling, tasks).Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("lineage tombstone renewed")
	}
	failCode(t, err, "COMPUTER_PARTICIPANT_NOT_FOUND")
	if err = s.RevokeApproval(context.Background(), status(t, s).Revision); err != nil {
		t.Fatal(err)
	}
	failCode(t, s.UpdateApproval(context.Background(), status(t, s).Revision, f.approval), "AUTHORITY_COMPUTER_MISMATCH")
}
func TestUnknownAuthorityPublicationIsRetainedAcrossRenewalObservation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	a := f.approval.Clone()
	a.ExpiresAt = a.ExpiresAt.Add(time.Hour)
	err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a)
	if !OutcomeUnknown(err) {
		t.Fatalf("missing original unknown: %v", err)
	}
	original := err
	out, err := issuer.Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("poisoned owner issued lease")
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	s := restored(t, f)
	issuer = issuerLeases(t, s, f, ceiling, tasks)
	nativeLeaseRead(t, f, admittedLease(t, issuer, authority.Read))
	if !OutcomeUnknown(original) {
		t.Fatal("renewal erased original unknown")
	}
	// The one authority publication is observed, never retried by reissue.
	if status(t, s).Revision != 3 {
		t.Fatal("renewal republished authority state")
	}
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

func TestEmptyApprovalSurvivesRestoreWithoutCreatingAccess(t *testing.T) {
	f := emptyStateFixture(t)
	approve(t, f)
	p := admit(t, f)
	s := restored(t, f)
	v := snapshot(t, s, p.ParticipantID)
	if !status(t, s).ApprovalPresent || v.Approval == nil || !v.Approval.NoAccess() || v.Participant == nil || !v.Participant.Grant.Policy.NoAccess() || v.Participant.MutationOwnership != authority.NoOwnership {
		t.Fatal("empty approval confused with missing approval or gained access")
	}
	for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Write, authority.Verify, authority.Shell, authority.NetworkUse} {
		if err := authority.AuthorizeComputer(*v.Participant, *v.Approval, authority.Action{Identity: f.admission.Identity, Operation: authority.Operation{Kind: kind, WorkspaceID: "work", Path: f.workspace}}, f.clock.Now()); err == nil {
			t.Fatalf("restored empty authority permitted %s", kind)
		}
	}
	if err := s.RevokeApproval(context.Background(), status(t, s).Revision); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, s, p.ParticipantID).Approval != nil {
		t.Fatal("revocation became a connection-only approval")
	}
	if err := s.UpdateApproval(context.Background(), status(t, s).Revision, f.approval); err == nil {
		t.Fatal("stale empty approval resurrected after revocation")
	}
}

func TestEmptyApprovalRequiresLaterGenerationForScopeChanges(t *testing.T) {
	f := fixtureState(t)
	full := f.approval.Clone()
	approve(t, f)
	f.approval.Workspaces = nil
	f.approval.Capabilities = nil
	if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, f.approval); err == nil {
		t.Fatal("scope removal reused current generation")
	}
	f.approval.Generation++
	approve(t, f)
	full.Generation = f.approval.Generation
	if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, full); err == nil {
		t.Fatal("scope addition reused empty approval generation")
	}
	full.Generation++
	if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, full); err != nil {
		t.Fatal("normal new owner grant refused", err)
	}
}

func TestEmptyApprovalAndAdmissionRefuseResidualPermissions(t *testing.T) {
	for name, change := range map[string]func(*authority.Approval){
		"capability": func(a *authority.Approval) { a.Capabilities = []authority.Capability{authority.Read} },
		"network":    func(a *authority.Approval) { a.Network = authority.ApprovedNetwork },
		"commands":   func(a *authority.Approval) { a.Commands = authority.WorkspaceCommands },
		"exclusions": func(a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work"}}
		},
		"generation": func(a *authority.Approval) { a.Generation = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			f := emptyStateFixture(t)
			a := f.approval.Clone()
			change(&a)
			if err := f.store.UpdateApproval(context.Background(), 0, a); err == nil || status(t, f.store).Revision != 0 {
				t.Fatal("malformed empty approval persisted")
			}
		})
	}
	f := emptyStateFixture(t)
	approve(t, f)
	f.admission.Capabilities = []authority.Capability{authority.List}
	if _, err := f.store.Admit(context.Background(), status(t, f.store).Revision, f.admission, f.participant); err == nil {
		t.Fatal("empty admission gained listing authority")
	}
}

// Disposable native state + filesystem + published in-process contract. The
// trusted Task projection and clock are symbolic; no live route is exercised.
type contextNative struct {
	client.Workspace
	hook        func()
	inspections int
	request     client.ListRequest
}

func (n *contextNative) Inspect(ctx context.Context, r client.ListRequest) (*client.DirectoryBinding, error) {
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
	var f *workspace.Failure
	if !errors.As(workspace.Disclosed(err), &f) || f.Code != code || f.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
func nativeContext(t *testing.T, f stateFixture, l *execution.Lease) {
	t.Helper()
	out, err := leasedWorkspace(t, f, l, filesystem.New(f.home)).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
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
	n := &contextNative{Workspace: filesystem.New(f.home)}
	out, err := leasedWorkspace(t, f, first, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
	if out != nil || n.inspections != 0 {
		t.Fatal("old turn context reached native IO")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	nativeContext(t, f, second)
	store := restored(t, f)
	out, err = leasedWorkspace(t, f, second, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
	if out != nil || n.inspections != 0 {
		t.Fatal("closed owner served cached context")
	}
	expectContextFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	issuer = issuerLeases(t, store, f, ceiling, tasks)
	nativeContext(t, f, admittedLease(t, issuer, authority.List))
}

func TestNativeContextDiscardsRootAfterCurrentOwnerOrLeaseChanges(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), status(t, f.store).Revision, "main"); err != nil {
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
			if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
				t.Fatal(err)
			}
		}},
		{"approval expiry", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
			if err := f.store.UpdateApproval(context.Background(), status(t, f.store).Revision, a); err != nil {
				t.Fatal(err)
			}
			f.clock.ms.Add(2)
		}},
		{"fixed deadline", "AUTHORITY_EXPIRED", func(_ *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"trusted task revoked", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) { o.mutex.Lock(); o.binding = nil; o.mutex.Unlock() }},
		{"trusted turn rebound", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "other-turn" })
		}},
		{"owner unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
			n := &contextNative{Workspace: filesystem.New(f.home), hook: func() { test.change(t, f, tasks) }}
			out, err := leasedWorkspace(t, f, l, n).Catalogue(context.Background(), workspacesvc.CatalogueQuery{})
			if out != nil || n.inspections != 1 {
				t.Fatal("stale context disclosed")
			}
			expectContextFailure(t, err, test.code)
		})
	}
}

func TestNativeContextMissingTaskProofCannotAdmitAnOperation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer, err := execution.New(f.store, nil, f.clock, ceiling)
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
	tasks := &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn"}}
	ceiling := connector.ExecutionCeiling{Participant: *p, Approval: f.approval}
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	n := &contextNative{Workspace: filesystem.New(f.home)}
	out, err := leasedWorkspace(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest("nested"))
	if err != nil || out == nil || out.Root != filepath.Join(f.workspace, "src") || out.ApprovedRoot.Path != f.workspace || n.request.Workspace.Root != out.Root || n.request.RelativePath != "nested" {
		t.Fatalf("narrowed context: %v", err)
	}
}

func TestNativeContextKeepsObservedBindingOutOfPublishedList(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	out, err := leasedWorkspace(t, f, l, filesystem.New(f.home)).List(context.Background(), workspacesvc.ListQuery{WorkspaceID: "work", RelativePath: "."})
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
	f.store.disk.syncDirectory = func(int) error { calls++; return unix.EIO }
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if !OutcomeUnknown(err) || out.OriginalPublished || calls != 1 || kernel.Of(err) != kernel.Unknown {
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
	f.store.disk.syncDirectory = func(fd int) error { cancel(); return unix.Fsync(fd) }
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(ctx, connectorInput(f))
	if err == nil || out.OriginalPublished {
		t.Fatal("failed readback reported an original publication", out, err)
	}
	if kernel.Of(err) != kernel.Unknown {
		t.Fatal("failed readback after a committed Admit is not unknown", err)
	}
	var first *authority.Failure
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
	if f, ok := err.(*authority.Failure); ok && f.Code == code {
		return true
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, cause := range wrapped.Unwrap() {
			if hasFailureCode(cause, code) {
				return true
			}
		}
	case interface{ Unwrap() error }:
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
	if kernel.Of(err) != kernel.Refused || OutcomeUnknown(err) {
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
	if kernel.Of(err) != kernel.Refused {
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
	if kernel.Of(err) != kernel.Refused {
		t.Fatal("pre-publication refusal stopped being a clean refusal", err)
	}
}

// fill admits participants until the store holds its write bound of them, all
// by this holder and none revoked: nothing of it is provably gone.
func fill(t *testing.T, f stateFixture) {
	t.Helper()
	for i := range maxParticipants {
		admission, member := f.admission, f.participant
		admission.AuthorityID, member.ParticipantID = fmt.Sprintf("authority-%d", i), fmt.Sprintf("participant-%d", i)
		if _, err := f.store.Admit(context.Background(), status(t, f.store).Revision, admission, member); err != nil {
			t.Fatal(i, err)
		}
	}
}

// At the write bound, this build's own writes stay readable by 0.5.24, and the
// 257th participant is refused before publication while all 256 may be in use.
// A revoked one is removed to make room, and keeps answering as it did.
func TestNativeStoreRefusesThe257thParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	ctx, store := context.Background(), f.store
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused this build's write", err)
	}
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Admit(ctx, status(t, store).Revision, f.admission, f.participant)
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(after, written) {
		t.Fatal("257th participant written", err)
	}

	if err = store.RevokeParticipant(ctx, status(t, store).Revision, "participant-1"); err != nil {
		t.Fatal("write at the bound", err)
	}
	if _, err = store.Admit(ctx, status(t, store).Revision, f.admission, f.participant); err != nil {
		t.Fatal("refused while a revoked member holds the place", err)
	}
	if _, saved := store.current.Participants["participant-1"]; saved || len(store.current.Participants) != maxParticipants {
		t.Fatal("the revoked member stayed", len(store.current.Participants))
	}
	if snapshot(t, store, "participant-1").Participant != nil {
		t.Fatal("a removed member reads as live")
	}
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-1", "participant-1"
	_, err = store.Admit(ctx, status(t, store).Revision, admission, member)
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
	before := status(t, store).Revision
	if err = store.RevokeParticipant(ctx, before, "participant-1"); err != nil || status(t, store).Revision != before+1 {
		t.Fatal("a removed member is not revoked as it was", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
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
		approval.Workspaces = append(approval.Workspaces, authority.ApprovedWorkspace{WorkspaceID: id, Root: root, Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: fmt.Sprint(i + 1)}})
		admission.Policy.Workspaces = append(admission.Policy.Workspaces, authority.Scope{WorkspaceID: id, Root: root, Mode: authority.Subtree, Access: authority.ReadAccess})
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
	_, err := f.store.Admit(context.Background(), status(t, f.store).Revision, input, member)
	return err
}

// Many folders reach the byte bound long before the 256 places. There too the
// gone ones make room, for an admission and for a larger approval of the owner,
// and nothing of the running holder is removed for either.
func TestNativeStoreMakesRoomAtTheByteBound(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, later := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, approval); err != nil {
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
	update := func() error { return f.store.UpdateApproval(ctx, status(t, f.store).Revision, larger) }

	held := 0
	for held < maxParticipants && admit(held) == nil {
		held++
	}
	if held < 8 || held >= maxParticipants {
		t.Fatal("not the byte bound", held)
	}
	unchanged(func() error { return admit(held) })
	unchanged(update)

	// One revoked member gives room for one more.
	if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, "participant-0"); err != nil {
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
		if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, fmt.Sprintf("participant-%d", i)); err != nil {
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
	for next <= maxParticipants && admit(next) == nil {
		next++
	}
	if next > maxParticipants || len(f.store.current.Participants) == 0 {
		t.Fatal("not the byte bound", next, len(f.store.current.Participants))
	}
	reopen(t, &f)
	if err := admit(maxParticipants + 1); err != nil {
		t.Fatal("refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 1 {
		t.Fatal("gone members stayed", len(f.store.current.Participants))
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// A new holder's larger approval is saved though the earlier members fill the
// store.
func TestNativeStoreSavesALargerApprovalOverEarlierMembers(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, _ := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, approval); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxParticipants && admitAs(f, t, admission, i) == nil; i++ {
	}
	reopen(t, &f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, larger); err != nil {
		t.Fatal("the owner's approval is refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 0 {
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

// Room is made by lineage, a delegation is bound like an admission, and a write
// that is refused after it made room removes nothing.
func TestNativeStoreRoomByLineageAndAfterARefusedWrite(t *testing.T) {
	ctx := context.Background()
	delegate := func(t *testing.T, f stateFixture, parent, id string) error {
		t.Helper()
		_, err := f.store.Delegate(ctx, status(t, f.store).Revision, parent, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: id, Role: authority.Agent, MutationOwnership: authority.NoOwnership}})
		return err
	}
	admit := func(t *testing.T, f stateFixture, id string) error {
		t.Helper()
		admission, identity := f.admission, f.participant
		admission.AuthorityID, identity.ParticipantID = "authority-"+id, id
		_, err := f.store.Admit(ctx, status(t, f.store).Revision, admission, identity)
		return err
	}
	revoke := func(t *testing.T, f stateFixture, id string) {
		t.Helper()
		if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, id); err != nil {
			t.Fatal(id, err)
		}
	}
	// full fills the places that the named participants leave free.
	full := func(t *testing.T, f stateFixture) {
		t.Helper()
		for i := 0; len(f.store.current.Participants) < maxParticipants; i++ {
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
		"a delegation at a full live bound": func(t *testing.T, f stateFixture) {
			full(t, f)
			before := f.store.current.Revision
			failCode(t, delegate(t, f, "filler-0", "child"), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if f.store.current.Revision != before || len(f.store.current.Participants) != maxParticipants {
				t.Fatal("a refused delegation changed the state")
			}
		},
		"a removed child is not delegated again, a live sibling stays": func(t *testing.T, f stateFixture) {
			for _, write := range []error{admit(t, f, "parent"), delegate(t, f, "parent", "gone"), delegate(t, f, "gone", "grandchild"), delegate(t, f, "parent", "sibling")} {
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
			failCode(t, delegate(t, f, "parent", "gone"), "AUTHORITY_TASK_MISMATCH")
			failCode(t, delegate(t, f, "gone", "other"), "COMPUTER_PARTICIPANT_NOT_FOUND")
			if err := delegate(t, f, "parent", "sibling"); err != nil {
				t.Fatal("the live sibling is not answered", err)
			}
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
			_, err = f.store.Admit(cancelled, revision, admission, identity)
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
			for day := range maxParticipants + 40 {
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
			if len(f.store.current.Participants) > maxParticipants {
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
// earlier participant it delegated from or answered for again.
func TestNativeStoreMakingRoomKeepsWhatTheHolderWorksWith(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	reopen(t, &f)
	ctx, store := context.Background(), f.store
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-7", "participant-7"
	if _, err := store.Admit(ctx, status(t, store).Revision, admission, member); err != nil {
		t.Fatal("an identical admission is observed", err)
	}
	// This one passes the bound: the earlier holder's participants go.
	child := authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Agent, MutationOwnership: authority.NoOwnership}}
	if _, err := store.Delegate(ctx, status(t, store).Revision, "participant-3", child); err != nil {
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
