//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Fixture limits: every root is a disposable private directory under the
// test's temporary directory. No Farol profile, claim, owner or process
// exists; the whole preservation is pinned by the boot native tests.

const operation = "835a913b-bc20-42c6-bf56-9b83852cde3c"

// preservedRoot is a profile root with its three children, a Chat holding a
// journal and a result, and the extra entries named.
func preservedRoot(t *testing.T, extra ...string) (profile.Binding, profile.Root) {
	t.Helper()
	root := recoveryRoot(t, "", "selected")
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root.Path, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writePrivate(t, filepath.Join(root.Path, "chat", "chat-lifecycle.json"), "{}")
	for _, name := range extra {
		if name == "profile.json" {
			writePrivate(t, filepath.Join(root.Path, name), `{"profile":1}`)
			continue
		}
		archive := filepath.Join(root.Path, name)
		if err := os.Mkdir(archive, 0700); err != nil {
			t.Fatal(err)
		}
		writePrivate(t, filepath.Join(archive, "chat-lifecycle.json"), "[]")
	}
	return bindingOf(t, root.Path), statRoot(t, filepath.Join(root.Path, "chat"))
}

func archiveName(n int) string { return fmt.Sprintf("chat-retired-835a913b-bc20-42c6-bf56-%012x", n) }

func TestPreservedInventoryVerifiesTheCapturedProfileUnchanged(t *testing.T) {
	binding, chat := preservedRoot(t, "profile.json", archiveName(1))
	inventory, err := capturePreserved(context.Background(), binding, operation, chat)
	if err != nil {
		t.Fatal("exact profile refused", err)
	}
	if err := inventory.Verify(context.Background(), nil); err != nil {
		t.Fatal("unchanged profile refused", err)
	}
	for name, change := range map[string]func(t *testing.T, root, chat string){
		"unknown root entry": func(t *testing.T, root, _ string) { writePrivate(t, filepath.Join(root, "unknown"), "") },
		"metadata": func(t *testing.T, root, _ string) {
			writePrivate(t, filepath.Join(root, "profile.json"), `{"profile":2}`)
		},
		"prior archive": func(t *testing.T, root, _ string) {
			writePrivate(t, filepath.Join(root, archiveName(1), "chat-lifecycle.json"), "{}")
		},
		"chat": func(t *testing.T, _, chat string) { writePrivate(t, filepath.Join(chat, "late"), "") },
	} {
		t.Run(name, func(t *testing.T) {
			binding, chat := preservedRoot(t, "profile.json", archiveName(1))
			inventory, err := capturePreserved(context.Background(), binding, operation, chat)
			if err != nil {
				t.Fatal(err)
			}
			change(t, binding.Root, chat.Path)
			if err := inventory.Verify(context.Background(), nil); err == nil {
				t.Fatal("changed profile verified")
			}
		})
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := inventory.Verify(cancelled, nil); err != handoff.Refused {
		t.Fatal(err)
	}
	if err := (*preservedInventory)(nil).Verify(context.Background(), nil); err != handoff.Refused {
		t.Fatal(err)
	}
}

func TestPreservedInventoryVerifiesOnlyTheKnownRelocation(t *testing.T) {
	binding, chat := preservedRoot(t)
	inventory, err := capturePreserved(context.Background(), binding, operation, chat)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(binding.Root, "chat-retired-"+operation)
	if err := os.Rename(chat.Path, archive); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(chat.Path, 0700); err != nil {
		t.Fatal(err)
	}
	preserved := &store.RecoveryPreservation{Archive: recovery.RecoveryRoot(statRoot(t, archive))}
	if err := inventory.Verify(context.Background(), preserved); err != nil {
		t.Fatal("known relocation refused", err)
	}
	if err := inventory.Verify(context.Background(), nil); err == nil {
		t.Fatal("a relocated Chat verified as the original")
	}
	other := &store.RecoveryPreservation{Archive: recovery.RecoveryRoot(statRoot(t, archive))}
	other.Archive.Path = filepath.Join(binding.Root, archiveName(2))
	if err := inventory.Verify(context.Background(), other); err != handoff.Refused {
		t.Fatal("another archive name verified", err)
	}
}

func TestCapturePreservedRefusesAnUnknownOrExcessiveRoot(t *testing.T) {
	nine := make([]string, 9)
	for n := range nine {
		nine[n] = archiveName(n)
	}
	for name, extra := range map[string][]string{
		"unknown entry":     {"chat-retired-not-a-uuid"},
		"selected archive":  {"chat-retired-" + operation},
		"nine archives":     nine,
		"uppercase archive": {"chat-retired-835A913B-bc20-42c6-bf56-9b83852cde3c"},
	} {
		binding, chat := preservedRoot(t, extra...)
		if inventory, err := capturePreserved(context.Background(), binding, operation, chat); inventory != nil || err != handoff.Refused {
			t.Errorf("%s: capture = %v, %v", name, inventory, err)
		}
	}
	binding, chat := preservedRoot(t, nine[:8]...)
	if _, err := capturePreserved(context.Background(), binding, operation, chat); err != nil {
		t.Fatal("eight prior archives refused", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if inventory, err := capturePreserved(cancelled, binding, operation, chat); inventory != nil || err != handoff.Refused {
		t.Fatal(inventory, err)
	}
	if snapshot, err := (PreservedInventory{}).Capture(cancelled, recovery.RecoveryProfile(binding), operation, recovery.RecoveryRoot(chat)); snapshot != nil || err != handoff.Refused {
		t.Fatal("a refused capture returned a snapshot", snapshot, err)
	}
}

func TestPreservedNamespacesAdmitAnEmptyChainUpTo1024Pairs(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	computer, chat, task := recoveryRoot(t, parent, "computer"), recoveryRoot(t, parent, "chat"), recoveryRoot(t, parent, "task")
	for _, name := range []string{"computer-access.json", "computer-access.lock", ".mutation-writer.lock"} {
		writePrivate(t, filepath.Join(computer.Path, name), "")
	}
	for _, name := range []string{"chat-lifecycle.claim", "chat-lifecycle.json", "chat-handoff.claim"} {
		writePrivate(t, filepath.Join(chat.Path, name), "")
	}
	for _, dir := range []string{filepath.Join(computer.Path, "mutations"), filepath.Join(chat.Path, "chat-results")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	computer, chat, task = statRoot(t, computer.Path), statRoot(t, chat.Path), statRoot(t, task.Path)
	if err := (PreservedInventory{}).Namespaces(context.Background(), recovery.RecoveryRoot(computer), recovery.RecoveryRoot(chat), recovery.RecoveryRoot(task), 0); err != nil {
		t.Fatal("an empty handoff chain refused", err)
	}
	for _, steps := range []int{-1, 1, 1025} {
		if err := preservedNamespaces(context.Background(), computer, chat, task, steps); !refused(err) {
			t.Fatalf("steps %d = %v", steps, err)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := preservedNamespaces(cancelled, computer, chat, task, 0); !refused(err) {
		t.Fatal(err)
	}
}

// Preservation refuses before any effect without its context, rechecks and
// exact plan, and never reports a started effect.
func TestPreserveNonemptyRefusesBeforeAnyEffect(t *testing.T) {
	ok := func() error { return nil }
	started := false
	start := func() { started = true }
	rechecks := store.PreservedRechecks{Handoff: ok, Lifecycle: ok, Results: ok, Original: ok, Started: start}
	in := recovery.PreservedRecoveryInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: filepath.Join(t.TempDir(), "absent")}, Selection: recovery.PreservedRecoverySelection{OperationID: operation}}
	v := recovery.PreservedRecoveryInspection{Plan: recovery.PreservedRecoveryPlan{Selection: in.Selection}}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	changed := errors.New("changed")
	for name, c := range map[string]struct {
		ctx      context.Context
		v        recovery.PreservedRecoveryInspection
		rechecks store.PreservedRechecks
	}{
		"cancelled":         {cancelled, v, rechecks},
		"no rechecks":       {context.Background(), v, store.PreservedRechecks{}},
		"no start":          {context.Background(), v, store.PreservedRechecks{Handoff: ok, Lifecycle: ok, Results: ok, Original: ok}},
		"other selection":   {context.Background(), recovery.PreservedRecoveryInspection{}, rechecks},
		"handoff changed":   {context.Background(), v, store.PreservedRechecks{Handoff: func() error { return changed }, Lifecycle: ok, Results: ok, Original: ok, Started: start}},
		"lifecycle changed": {context.Background(), v, store.PreservedRechecks{Handoff: ok, Lifecycle: func() error { return changed }, Results: ok, Original: ok, Started: start}},
		"results changed":   {context.Background(), v, store.PreservedRechecks{Handoff: ok, Lifecycle: ok, Results: func() error { return changed }, Original: ok, Started: start}},
	} {
		if p, err := preserveNonempty(c.ctx, in, c.v, c.rechecks); p != nil || err != handoff.Refused {
			t.Errorf("%s: preserve = %v, %v", name, p, err)
		}
	}
	// An absent parent fails its qualification before any effect.
	if p, err := (PreservedArchive{}).Preserve(context.Background(), in, v, rechecks); p != nil || err == nil {
		t.Fatalf("PreservedArchive.Preserve = %v, %v", p, err)
	}
	if started {
		t.Fatal("a refused preservation reported a started effect")
	}
}
