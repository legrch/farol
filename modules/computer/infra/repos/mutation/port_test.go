package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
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
	selection := port.ClosedMutationSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	if portTestJSON(t, repoSelection(selection)) != portTestJSON(t, selection) {
		t.Fatal("selection mapping lost a field")
	}
	settled := []port.ClosedSettledRecord{{Key: "a", SHA256: "b", Binding: portTestBinding()}}
	if portTestJSON(t, settledRecords(settled)) != portTestJSON(t, settled) || settledRecords(nil) != nil || settledRecords([]port.ClosedSettledRecord{}) == nil {
		t.Fatal("settled selection mapping changed")
	}
	preserved := []port.ClosedPreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: portTestIdentity()}, {Key: "c", SHA256: "d", Identity: portTestIdentity()}}
	if portTestJSON(t, preservedRecords(preserved)) != portTestJSON(t, preserved) || preservedRecords(nil) != nil || preservedRecords([]port.ClosedPreservedRecord{}) == nil {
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
		err := preservedVisitor(func(v port.ClosedPreservedInspection) error {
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
	pselection := port.ClosedMutationSelection(selection)
	i := Inspector{}
	for _, root := range []Root{invalid, unopened} {
		proot := portRoot(root)
		_, want := InspectSettled(ctx, root, selection, nil, func(SettledInspection) error { return nil })
		if got := i.InspectSettled(ctx, proot, pselection, nil, func(port.ClosedSettledInspection) error { return nil }); !portTestSame(got, want) {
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

// Real closed empty store on Darwin: both inspections hand over every field of
// the store's own value, and the visitor's error comes back unchanged.
func TestInspectorEmptyRoundTrip(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("closed empty inspection is Darwin-only")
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
	err = Inspector{}.InspectClosedEmpty(context.Background(), portRoot(root), func(v port.ClosedEmptyInspection) error {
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
	if runtime.GOOS != "darwin" {
		t.Skip("the machine-restart inspection is Darwin-only")
	}
	raw, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.bootsessionuuid").Output()
	if err != nil {
		t.Fatal(err)
	}
	session := strings.ToLower(strings.TrimSpace(string(raw)))
	ctx := context.Background()
	root := Root{Path: "/private/tmp/never-opened-by-port-test", Device: 1, Inode: 2}
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	got := Inspector{}.InspectPreservedAfterRestart(ctx, portRoot(root), port.ClosedMutationSelection(selection), nil, session, func(port.ClosedPreservedInspection) error {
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
