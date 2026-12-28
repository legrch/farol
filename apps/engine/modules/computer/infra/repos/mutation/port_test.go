package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func portTestJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func portTestIdentity() domain.Identity {
	return domain.Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: domain.ScopeConnector, ProfileID: "profile", ComputerID: "computer"}
}

func portTestBinding() domain.Binding {
	return domain.Binding{Identity: portTestIdentity(), WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: domain.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "s", TaskID: "t", ParticipantID: "p", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: domain.EditKind},
		Scratch:   domain.ScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: domain.DirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
}

// Field names are shared by both sides, so equal JSON proves no field is lost.
func TestInspectorMappingCopiesEveryField(t *testing.T) {
	root := Root{Path: "/profile/computer", Device: 11, Inode: 12, OwnerUID: 501}
	if got := portRoot(root); portTestJSON(t, got) != portTestJSON(t, root) || repoRoot(got) != root {
		t.Fatal("root mapping lost a field")
	}
	selection := inspection.MutationSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	if portTestJSON(t, repoSelection(selection)) != portTestJSON(t, selection) {
		t.Fatal("selection mapping lost a field")
	}
	settled := []inspection.SettledRecord{{Key: "a", SHA256: "b", Binding: portTestBinding()}}
	if portTestJSON(t, settledRecords(settled)) != portTestJSON(t, settled) || settledRecords(nil) != nil || settledRecords([]inspection.SettledRecord{}) == nil {
		t.Fatal("settled selection mapping changed")
	}
	preserved := []inspection.PreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: portTestIdentity()}, {Key: "c", SHA256: "d", Identity: portTestIdentity()}}
	want := []ExpectedPreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: portTestIdentity()}, {Key: "c", SHA256: "d", Identity: portTestIdentity()}}
	if !reflect.DeepEqual(preservedRecords(preserved), want) || preservedRecords(nil) != nil || preservedRecords([]inspection.PreservedRecord{}) == nil {
		t.Fatal("preserved selection mapping changed")
	}
	record := SettledRetainedRecord{Key: "a", SHA256: "b", Identity: portTestIdentity()}
	if portTestJSON(t, portRetained(record)) != portTestJSON(t, record) {
		t.Fatal("retained mapping lost a field")
	}
	empty := EmptyInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16}
	if portTestJSON(t, portEmpty(empty)) != portTestJSON(t, empty) {
		t.Fatal("empty mapping lost a field")
	}
	for _, retained := range [][]SettledRetainedRecord{nil, {}, {record, record}} {
		source := PreservedInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: retained, ReservedProcesses: 2}
		calls := 0
		err := preservedVisitor(func(v inspection.PreservedInspection) error {
			calls++
			if portTestJSON(t, v) != portTestJSON(t, source) {
				t.Fatal("preserved mapping changed", portTestJSON(t, v))
			}
			return nil
		})(source)
		if err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	}
	if preservedVisitor(nil) != nil {
		t.Fatal("nil visitor became non-nil")
	}
}

// Every field and every element carries a distinct value, so a swapped field
// (LockDevice for LockInode, Key for SHA256) or a dropped element changes the
// JSON. Portable: no store, lock or native flag is involved.
func portTestRetained(i int) SettledRetainedRecord {
	identity := portTestIdentity()
	identity.OperationID = fmt.Sprintf("operation-%d", i)
	identity.TaskEpoch = uint64(70 + i)
	return SettledRetainedRecord{Key: fmt.Sprintf("key-%d", i), SHA256: fmt.Sprintf("sha-%d", i), Identity: identity}
}

func portTestVisit[V, S any](t *testing.T, name string, wrap func(func(V) error) func(S) error, source S) {
	t.Helper()
	calls, want := 0, errors.New(name+" visitor error")
	err := wrap(func(v V) error {
		calls++
		if got, expected := portTestJSON(t, v), portTestJSON(t, source); got != expected {
			t.Fatalf("%s mapping changed:\n got %s\nwant %s", name, got, expected)
		}
		return want
	})(source)
	if err != want || calls != 1 {
		t.Fatal(name, "visitor not called once or error replaced", err, calls)
	}
	if wrap(nil) != nil {
		t.Fatal(name, "nil visitor became non-nil")
	}
}

func TestInspectorVisitorsAndOwnerRecordsCopyEveryField(t *testing.T) {
	root := Root{Path: "/profile/computer", Device: 11, Inode: 12, OwnerUID: 501}
	settled := SettledInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]SettledRetainedRecord{portTestRetained(0), portTestRetained(1)}}
	portTestVisit(t, "settled", settledVisitor, settled)
	interrupted := InterruptedChatSettledInspection{Root: root, MutationsDevice: 23, MutationsInode: 24, LockDevice: 25, LockInode: 26}
	for i := range interrupted.Retained {
		interrupted.Retained[i] = portTestRetained(10 + i)
	}
	portTestVisit(t, "interrupted", interruptedVisitor, interrupted)
	for _, retained := range [][]SettledRetainedRecord{nil, {}, {portTestRetained(20), portTestRetained(21), portTestRetained(22)}} {
		portTestVisit(t, "preserved", preservedVisitor, PreservedInspection{Root: root, MutationsDevice: 33, MutationsInode: 34, LockDevice: 35, LockInode: 36, Retained: retained, ReservedProcesses: 37})
	}
	for _, retained := range [][]OwnerRetainedRecord{nil, {}, {OwnerRetainedRecord(portTestRetained(30)), OwnerRetainedRecord(portTestRetained(31))}} {
		portTestVisit(t, "owner", ownerVisitor, OwnerInspection{Root: root, MutationsDevice: 43, MutationsInode: 44, LockDevice: 45, LockInode: 46, Retained: retained})
	}
	visits := 0
	if err := ownerVisitor(func(v inspection.OwnerInspection) error {
		visits++
		if v.Retained != nil {
			t.Fatal("nil owner retained became non-nil")
		}
		return nil
	})(OwnerInspection{}); err != nil || visits != 1 {
		t.Fatal(err, visits)
	}

	selection := inspection.MutationSelection{OwnerID: "owner-1", ProfileID: "profile-2", ComputerID: "computer-3"}
	if portTestJSON(t, ownerSelection(selection)) != portTestJSON(t, selection) || portTestJSON(t, repoSelection(selection)) != portTestJSON(t, selection) {
		t.Fatal("selection mapping changed")
	}
	first, second := portTestBinding(), portTestBinding()
	second.Identity.OperationID, second.WorkspaceID, second.Scratch.RootIdentity = "operation-2", "workspace-2", domain.DirectoryIdentity{Device: "18", Inode: "19"}
	owners := []inspection.OwnerRecord{{Key: "owner-key-1", SHA256: "owner-sha-1", Binding: first}, {Key: "owner-key-2", SHA256: "owner-sha-2", Binding: second}}
	if got, want := portTestJSON(t, ownerRecords(owners)), portTestJSON(t, owners); got != want {
		t.Fatalf("owner records changed:\n got %s\nwant %s", got, want)
	}
	if ownerRecords(nil) != nil || ownerRecords([]inspection.OwnerRecord{}) == nil {
		t.Fatal("owner records nil or empty identity changed")
	}
	settledRecs := []inspection.SettledRecord{{Key: "settled-key-1", SHA256: "settled-sha-1", Binding: first}, {Key: "settled-key-2", SHA256: "settled-sha-2", Binding: second}}
	if got, want := portTestJSON(t, settledRecords(settledRecs)), portTestJSON(t, settledRecs); got != want {
		t.Fatalf("settled records changed:\n got %s\nwant %s", got, want)
	}
}

func portTestSame(got, want error) bool {
	return got != nil && fmt.Sprintf("%T %v", got, got) == fmt.Sprintf("%T %v", want, want)
}

// Invalid input and a nil visitor reach the same function with the same
// refusal; the adapter adds no validation of its own.
func TestInspectorRefusesExactlyLikeTheStore(t *testing.T) {
	ctx := context.Background()
	invalid := Root{Path: "relative", Device: 1, Inode: 2}
	unopened := Root{Path: "/private/tmp/never-opened-by-port-test", Device: 1, Inode: 2}
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	pselection := inspection.MutationSelection(selection)
	i := Inspector{}
	for _, root := range []Root{invalid, unopened} {
		proot := portRoot(root)
		_, want := InspectSettled(ctx, root, selection, nil, func(SettledInspection) error { return nil })
		if got := i.InspectSettled(ctx, proot, pselection, nil, func(inspection.SettledInspection) error { return nil }); !portTestSame(got, want) {
			t.Fatal("settled", got, want)
		}
		_, want = InspectSettled(ctx, root, selection, nil, nil)
		if got := i.InspectSettled(ctx, proot, pselection, nil, nil); !portTestSame(got, want) {
			t.Fatal("settled nil visitor", got, want)
		}
		_, want = InspectInterruptedChatSettled(ctx, root, selection, nil, nil)
		if got := i.InspectInterrupted(ctx, proot, pselection, nil, nil); !portTestSame(got, want) {
			t.Fatal("interrupted", got, want)
		}
		_, want = InspectPreserved(ctx, root, selection, nil, nil)
		if got := i.InspectPreserved(ctx, proot, pselection, nil, nil); !portTestSame(got, want) {
			t.Fatal("preserved", got, want)
		}
		_, want = InspectPreservedAfterMachineRestart(ctx, root, selection, nil, "session", nil)
		if got := i.InspectPreservedAfterRestart(ctx, proot, pselection, nil, "session", nil); !portTestSame(got, want) {
			t.Fatal("preserved after restart", got, want)
		}
		want = WithClosedEmptyInspection(ctx, root, nil)
		if got := i.InspectClosedEmpty(ctx, proot, nil); !portTestSame(got, want) {
			t.Fatal("closed empty", got, want)
		}
		_, want = InspectOwnerCompleted(ctx, root, OwnerSelection(selection), nil, nil)
		if got := i.InspectOwner(ctx, proot, pselection, nil, nil); !portTestSame(got, want) {
			t.Fatal("owner", got, want)
		}
		_, want = InspectEmpty(ctx, root)
		if got, err := i.InspectEmpty(ctx, proot); got != nil || !portTestSame(err, want) {
			t.Fatal("empty", got, err, want)
		}
	}
}

// Real closed empty store: both inspections hand over every field of
// the store's own value, and the visitor's error comes back unchanged.
func TestInspectorEmptyRoundTrip(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("closed empty inspection needs Darwin or Linux descriptors")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(path, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, ".mutation-writer.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	root := Root{Path: path, Device: uint64(st.Dev), Inode: st.Ino, OwnerUID: st.Uid}
	direct, err := InspectEmpty(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := Inspector{}.InspectEmpty(context.Background(), portRoot(root))
	if err != nil || portTestJSON(t, mapped) != portTestJSON(t, direct) {
		t.Fatal("empty inspection mapping changed", err)
	}
	var closed string
	if err := WithClosedEmptyInspection(context.Background(), root, func(v EmptyInspection) error { closed = portTestJSON(t, v); return nil }); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("visitor refused")
	visits := 0
	err = Inspector{}.InspectClosedEmpty(context.Background(), portRoot(root), func(v inspection.EmptyInspection) error {
		visits++
		if portTestJSON(t, v) != closed {
			t.Fatal("closed empty mapping changed")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || visits != 1 {
		t.Fatal(err, visits)
	}
}

// The restart variant is the one reached: with the machine's current boot
// session pinned as the before-session it refuses as an unverified restart,
// unlike the ordinary preserved inspection given the same input.
func TestInspectorRestartReachesTheRestartInspection(t *testing.T) {
	var raw []byte
	var err error
	switch runtime.GOOS {
	case "darwin":
		raw, err = exec.Command("/usr/sbin/sysctl", "-n", "kern.bootsessionuuid").Output()
	case "linux":
		raw, err = os.ReadFile("/proc/sys/kernel/random/boot_id")
	default:
		t.Skip("the machine-restart inspection needs a Darwin or Linux boot session")
	}
	if err != nil {
		t.Fatal(err)
	}
	session := strings.ToLower(strings.TrimSpace(string(raw)))
	ctx := context.Background()
	root := Root{Path: "/private/tmp/never-opened-by-port-test", Device: 1, Inode: 2}
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	got := Inspector{}.InspectPreservedAfterRestart(ctx, portRoot(root), inspection.MutationSelection(selection), nil, session, func(inspection.PreservedInspection) error {
		t.Fatal("unverified restart reached the visitor")
		return nil
	})
	_, want := InspectPreservedAfterMachineRestart(ctx, root, selection, nil, session, func(PreservedInspection) error { return nil })
	_, ordinary := InspectPreserved(ctx, root, selection, nil, func(PreservedInspection) error { return nil })
	var failure *Failure
	if !portTestSame(got, want) || portTestSame(got, ordinary) || !errors.As(got, &failure) || failure.Code != "COMPUTER_MACHINE_RESTART_UNVERIFIED" {
		t.Fatal("restart inspection not reached", got, want, ordinary)
	}
}
