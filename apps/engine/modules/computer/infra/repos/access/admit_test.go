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

	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
)

// Real disposable filesystem/state + published Computer contract. Task admission
// and time are controlled fixtures; no provider, production settings or route is
// exercised. Every composite uses ONE already admitted fixed operation lease.
type discoveryNative struct {
	storeport.Workspace
	reads, inspections []string
	hook               func(kind, path string)
}

func (n *discoveryNative) Read(ctx context.Context, r storeport.ReadRequest) (*storeport.ReadResponse, error) {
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
func (n *discoveryNative) Inspect(ctx context.Context, r storeport.ListRequest) (*storeport.DirectoryBinding, error) {
	n.inspections = append(n.inspections, r.Workspace.WorkspaceID+":"+r.RelativePath)
	out, err := n.Workspace.(storeport.Workspace).Inspect(ctx, r)
	if n.hook != nil {
		n.hook("inspect", r.RelativePath)
	}
	return out, err
}
func (n *discoveryNative) List(context.Context, storeport.ListRequest) (*storeport.ListResponse, error) {
	panic("discovery must inspect the directory without enumerating children")
}

// RevokeApproval writes the revoked state that a saved store may hold: no
// approval, and the seen generation kept.
func (s *Store) RevokeApproval(ctx context.Context, revision uint64) error {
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
func discoveryContract(t *testing.T, f stateFixture, lease capability.ExecutionAccessRepository, n storeport.Workspace) *workspacect.Contract {
	t.Helper()
	s, err := workspacesvc.NewForExecution(lease, n, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	return workspacect.New(s)
}
func catalogueRequest(l capability.ExecutionAccessRepository) workspacect.CatalogueRequest {
	b := l.Binding()
	return workspacect.CatalogueRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: 99, CallID: "disposable-catalogue"}
}
func bootstrapRequest(l capability.ExecutionAccessRepository, directory string) workspacect.BootstrapRequest {
	r := catalogueRequest(l)
	return workspacect.BootstrapRequest{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: "disposable-bootstrap", WorkspaceID: "work", RelativeDirectory: directory}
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
	l := admittedLease(t, issuerLeases(t, f.store, f, connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := discoveryContract(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest(l, "nested/leaf"))
	if err != nil || out == nil || !out.Complete || out.Root != filepath.Join(f.workspace, "src") || out.ApprovedRoot.Path != f.workspace || out.TurnID != l.Binding().TurnID || out.Generation != 99 || out.CallID != "disposable-bootstrap" {
		t.Fatalf("native bootstrap: %v", err)
	}
	if !slices.Equal(n.reads, []string{"AGENTS.md", "nested/AGENTS.md", "nested/leaf/AGENTS.md", "AGENTS.md", "nested/AGENTS.md", "nested/leaf/AGENTS.md"}) || len(n.inspections) != 2 {
		t.Fatal("native traversal escaped scope")
	}
	if v, ok := out.Instructions[0].(workspacect.ReadInstruction); !ok || v.Text != "root rules" {
		t.Fatal("ancestor escaped or contract variant lost")
	}
	if _, ok := out.Instructions[2].(workspacect.MissingInstruction); !ok {
		t.Fatal("missing became unavailable")
	}
	// Published DTOs are independent of subsequent native edits and policy copies.
	writeInstruction(t, f, "src/AGENTS.md", "later edit")
	if out.Instructions[0].(workspacect.ReadInstruction).Text != "root rules" {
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
			l := admittedLease(t, issuerLeases(t, f.store, f, connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
			out, err := discoveryContract(t, f, l, filesystem.New(f.home)).Bootstrap(context.Background(), bootstrapRequest(l, "."))
			if err != nil || out == nil || out.Complete {
				t.Fatalf("unavailability: %v", err)
			}
			if v, ok := out.Instructions[0].(workspacect.UnavailableInstruction); !ok || v.Code != test.code || v.RelativePath != "AGENTS.md" {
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
	out, err := discoveryContract(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest(l, "."))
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
			out, err := discoveryContract(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest(l, "nested"))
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
	l := admittedLease(t, issuerLeases(t, f.store, f, connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.List)
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := discoveryContract(t, f, l, n).Catalogue(context.Background(), catalogueRequest(l))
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
	out, err = discoveryContract(t, f, l, n).Catalogue(context.Background(), catalogueRequest(l))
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
	for _, l := range []*executionsvc.Lease{first, admittedLease(t, issuer, authority.List)} {
		contract := discoveryContract(t, f, l, filesystem.New(f.home))
		if out, err := contract.Bootstrap(context.Background(), bootstrapRequest(l, ".")); err != nil || out == nil || !out.Complete {
			t.Fatalf("outer expiry bootstrap: %v", err)
		}
		if out, err := contract.Catalogue(context.Background(), catalogueRequest(l)); err != nil || out == nil {
			t.Fatalf("outer expiry catalogue: %v", err)
		}
	}
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	n := &discoveryNative{Workspace: filesystem.New(f.home)}
	out, err := discoveryContract(t, f, first, n).Bootstrap(context.Background(), bootstrapRequest(first, "."))
	if out != nil || len(n.inspections) != 0 {
		t.Fatal("old turn entered native")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	// Reconnect and cold restore create new issuers from the SAME seal and
	// current trusted Task projection. They do not renew the old execution.
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	if out, err := discoveryContract(t, f, second, n).Bootstrap(context.Background(), bootstrapRequest(second, ".")); err != nil || out == nil {
		t.Fatalf("fresh trusted turn: %v", err)
	}
	store := restored(t, f)
	old, err := discoveryContract(t, f, second, n).Catalogue(context.Background(), catalogueRequest(second))
	if old != nil {
		t.Fatal("closed owner served cached collection")
	}
	expectContextFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	third := admittedLease(t, issuerLeases(t, store, f, ceiling, tasks), authority.List)
	if out, err := discoveryContract(t, f, third, n).Bootstrap(context.Background(), bootstrapRequest(third, ".")); err != nil || out == nil {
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

func (l *observedLease) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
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
			l := admittedLease(t, issuerLeases(t, f.store, f, connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}, tasks), authority.Read)
			observed := &observedLease{ExecutionAccessRepository: l, hook: func(calls int) {
				if calls == 2 {
					test.change(t, f, tasks)
				}
			}}
			n := &discoveryNative{Workspace: filesystem.New(f.home)}
			out, err := discoveryContract(t, f, observed, n).Catalogue(context.Background(), catalogueRequest(l))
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
	out, err := discoveryContract(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest(l, "."))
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
			out, err := discoveryContract(t, f, l, n).Bootstrap(context.Background(), bootstrapRequest(l, "."))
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
func fixtureLeases(t *testing.T) (stateFixture, connectordomain.ExecutionCeiling, *leaseTasks) {
	t.Helper()
	f := fixtureState(t)
	f.admission.ExpiresAt = f.clock.Now().Add(time.Second)
	approve(t, f)
	p := admit(t, f)
	return f, connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}, &leaseTasks{binding: &authority.Binding{Identity: f.admission.Identity, ParticipantID: p.ParticipantID, TurnID: "trusted-turn-1"}}
}
func issuerLeases(t *testing.T, s *Store, f stateFixture, ceiling connectordomain.ExecutionCeiling, tasks *leaseTasks) *executionsvc.Capability {
	t.Helper()
	issuer, err := executionsvc.New(s, tasks, f.clock, ceiling)
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}
func admittedLease(t *testing.T, s *executionsvc.Capability, kind authority.Capability) *executionsvc.Lease {
	t.Helper()
	l, err := s.Admit(context.Background(), kind)
	if err != nil || l == nil {
		t.Fatalf("lease: %v", err)
	}
	return l.(*executionsvc.Lease)
}
func leaseRequest(f stateFixture, l *executionsvc.Lease) workspacesvc.ReadQuery {
	b := l.Binding()
	return workspacesvc.ReadQuery{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: 99, CallID: "disposable-read", WorkspaceID: "work", RelativePath: "README.md"}
}
func nativeLeaseRead(t *testing.T, f stateFixture, l *executionsvc.Lease) {
	t.Helper()
	s := workspacesvc.New(l, filesystem.New(f.home), f.clock)
	r := leaseRequest(f, l)
	out, err := s.Read(context.Background(), r)
	if err != nil || out == nil || out.Text != "disposable Brain/code read\n" || out.TurnID != r.TurnID || out.CallID != r.CallID {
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
	listing, err := workspacesvc.New(listLease, filesystem.New(f.home), f.clock).List(context.Background(), workspacesvc.ListQuery{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "main", TurnID: listLease.Binding().TurnID, CallID: "list", WorkspaceID: "work", RelativePath: "."})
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
	failCode(t, first.WithSnapshot(context.Background(), "main", func(port.AccessSnapshot) error { return nil }), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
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
	storeport.Workspace
	hook  func()
	reads int
}

func (n *leaseNative) Read(ctx context.Context, r storeport.ReadRequest) (*storeport.ReadResponse, error) {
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
			out, err := workspacesvc.New(l, n, f.clock).Read(context.Background(), leaseRequest(f, l))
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
				nativeLeaseRead(t, f, fresh.(*executionsvc.Lease))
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
	failCode(t, l.WithSnapshot(context.Background(), "child", func(port.AccessSnapshot) error { return nil }), "COMPUTER_PARTICIPANT_NOT_FOUND")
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
	storeport.Workspace
	hook    func()
	lists   int
	request storeport.ListRequest
}

func (n *contextNative) List(ctx context.Context, r storeport.ListRequest) (*storeport.ListResponse, error) {
	n.lists++
	n.request = r
	out, err := n.Workspace.List(ctx, r)
	if n.hook != nil {
		n.hook()
	}
	return out, err
}
func contextRequest(f stateFixture, l *executionsvc.Lease) workspacect.ContextRequest {
	b := l.Binding()
	return workspacect.ContextRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: 99, CallID: "disposable-context", WorkspaceID: "work", RelativePath: "."}
}
func expectContextFailure(t *testing.T, err error, code string) {
	t.Helper()
	var f *workspacedomain.Failure
	if !errors.As(err, &f) || f.Code != code || f.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
func nativeContext(t *testing.T, f stateFixture, l *executionsvc.Lease) *workspacect.ContextResponse {
	t.Helper()
	out, err := workspacect.New(workspacesvc.New(l, filesystem.New(f.home), f.clock)).Context(context.Background(), contextRequest(f, l))
	if err != nil || out == nil || out.Root != f.workspace || out.ApprovedRoot.Path != f.workspace || out.ApprovedRoot.Device != f.approval.Workspaces[0].RootIdentity.Device || out.ApprovedRoot.Inode != f.approval.Workspaces[0].RootIdentity.Inode || out.Scope != "subtree" || out.TurnID != l.Binding().TurnID {
		t.Fatalf("renewed native context: %v", err)
	}
	return out
}

func TestNativeContextAcrossOuterExpiryNewTurnReconnectAndColdRestart(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	first := admittedLease(t, issuer, authority.List)
	f.clock.ms.Add(2000)
	nativeContext(t, f, first)
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	n := &contextNative{Workspace: filesystem.New(f.home)}
	out, err := workspacect.New(workspacesvc.New(first, n, f.clock)).Context(context.Background(), contextRequest(f, first))
	if out != nil || n.lists != 0 {
		t.Fatal("old turn context reached native IO")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	nativeContext(t, f, second)
	store := restored(t, f)
	out, err = workspacect.New(workspacesvc.New(second, n, f.clock)).Context(context.Background(), contextRequest(f, second))
	if out != nil || n.lists != 0 {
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
			out, err := workspacect.New(workspacesvc.New(l, n, f.clock)).Context(context.Background(), contextRequest(f, l))
			if out != nil || n.lists != 1 {
				t.Fatal("stale context disclosed")
			}
			expectContextFailure(t, err, test.code)
		})
	}
}

func TestNativeContextMissingTaskProofCannotAdmitAnOperation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer, err := executionsvc.New(f.store, nil, f.clock, ceiling)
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
	ceiling := connectordomain.ExecutionCeiling{Participant: *p, Approval: f.approval}
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	r := contextRequest(f, l)
	r.RelativePath = "nested"
	n := &contextNative{Workspace: filesystem.New(f.home)}
	out, err := workspacect.New(workspacesvc.New(l, n, f.clock)).Context(context.Background(), r)
	if err != nil || out == nil || out.Root != filepath.Join(f.workspace, "src") || out.ApprovedRoot.Path != f.workspace || n.request.Workspace.Root != out.Root || n.request.RelativePath != "nested" {
		t.Fatalf("narrowed context: %v", err)
	}
}

func TestNativeContextKeepsObservedBindingOutOfPublishedList(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
	b := l.Binding()
	out, err := workspacect.New(workspacesvc.New(l, filesystem.New(f.home), f.clock)).List(context.Background(), workspacect.ListRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: 99, CallID: "disposable-list", WorkspaceID: "work", RelativePath: "."})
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
