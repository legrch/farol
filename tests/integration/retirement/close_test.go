//go:build darwin || linux

package retirement_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/tests/support/role"
)

// descriptorOf is the one descriptor of this process that refers to path.
func descriptorOf(t *testing.T, path string) int {
	t.Helper()
	var named syscall.Stat_t
	if err := syscall.Lstat(path, &named); err != nil {
		t.Fatal(err)
	}
	var found []int
	for number, file := range role.Descriptors() {
		if file.Device == uint64(named.Dev) && file.Inode == named.Ino {
			found = append(found, number)
		}
	}
	if len(found) != 1 {
		t.Fatal("descriptors of", path, found)
	}
	return found[0]
}

// Every owner of a composed runtime whose release can fail is made to fail, by
// losing its own descriptor beneath it. Each later owner is still released and
// Close reports every failure in the order of the steps, which is therefore
// the release order: results, journal, access store, handoff store or fresh
// claim, mutation store, profile.
func TestNativeRuntimeCloseReleasesEveryOwnerInOrder(t *testing.T) {
	role.Native(t)
	// The first runtime of a process keeps descriptors of its own.
	if err := role.Start(t, role.Mutable(t, role.First(t)), role.Generation).Close(); err != nil {
		t.Fatal(err)
	}
	const profileClose = "PROFILE_CLEANUP_UNKNOWN"
	const mutationClose = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
	stores := []string{"CHAT_RESULT_STORAGE_UNKNOWN", "CHAT_JOURNAL_UNAVAILABLE",
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)"}
	for name, want := range map[string][]string{
		"host":  append(slices.Clone(stores), "CHAT_HANDOFF_STORE_UNKNOWN", mutationClose, profileClose),
		"fresh": append(slices.Clone(stores), "FRESH_SESSION_CLAIM_UNCONFIRMED", "close fresh-session-claim: bad file descriptor", mutationClose, profileClose),
	} {
		t.Run(name, func(t *testing.T) {
			launch := role.Mutable(t, role.First(t))
			if name == "fresh" {
				launch.StartupMode = "fresh"
			}
			before := role.Descriptors()
			runtime, err := role.Open(context.Background(), launch, role.Generation)
			if err != nil {
				t.Fatal(err)
			}
			root := launch.Profile.Root
			chat := filepath.Join(root, "chat")
			custody := filepath.Join(chat, "chat-handoff.claim")
			if name == "fresh" {
				sessions, err := filepath.Glob(filepath.Join(chat, "fresh-*", "chat"))
				if err != nil || len(sessions) != 1 {
					t.Fatal("the session's own Chat root", sessions, err)
				}
				chat, custody = sessions[0], filepath.Join(chat, "fresh-session.claim")
			}
			var owned []int
			for _, path := range []string{
				filepath.Join(chat, "chat-results", "chat-results.claim"),
				filepath.Join(chat, "chat-lifecycle.claim"),
				filepath.Join(root, "computer", "computer-access.lock"),
				filepath.Join(root, "computer", ".mutation-writer.lock"),
				custody,
				filepath.Join(root, "task"),
			} {
				owned = append(owned, descriptorOf(t, path))
			}
			for _, number := range owned {
				if err := syscall.Close(number); err != nil {
					t.Fatal(err)
				}
			}
			closed := runtime.Close()
			if closed == nil || closed.Error() != strings.Join(want, "\n") {
				t.Errorf("close failures:\n%q", strings.Split(fmt.Sprint(closed), "\n"))
			}
			if leaked := role.Opened(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
		})
	}
}

// From the start of its Close a runtime offers no method, and another caller of
// Close waits for that one run. Close is held where it waits for the journal
// that a retirement is replacing.
func TestNativeClosingRuntimeRefusesItsMethodsAndSharesTheOneClose(t *testing.T) {
	role.Native(t)
	launch := role.Mutable(t, role.First(t))
	client, desktop := container.Tunnel()
	runtime, err := container.NewNativeRuntime(context.Background(), launch, role.Generation, boot.BuildID, client, desktop)
	if err != nil {
		t.Fatal(err)
	}
	methods, err := runtime.Methods()
	if err != nil || len(methods) == 0 {
		t.Fatal("open runtime refused its methods", err)
	}
	entered, proceed := make(chan struct{}), make(chan struct{})
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.On, probe.Act = "journal replacement", func() { close(entered); <-proceed }
	prepared := make(chan error, 1)
	go func() {
		_, err := methods["core.retirement.prepare"].Handle(probe, prepareRequest(t))
		prepared <- err
	}()
	_ = within(t, entered, 5*time.Second, "prepare did not reach the replacement")
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- runtime.Close() }()
	// The result store gives up its claim in the step before the journal.
	deadline := time.Now().Add(5 * time.Second)
	for !unheld(t, filepath.Join(launch.Profile.Root, "chat", "chat-results", "chat-results.claim")) {
		if time.Now().After(deadline) {
			t.Fatal("close did not reach the journal")
		}
		time.Sleep(time.Millisecond)
	}
	if offered, err := runtime.Methods(); offered != nil || err == nil || err.Error() != "native_runtime_unavailable" {
		t.Error("closing runtime served its methods", err)
	}
	go func() { second <- runtime.Close() }()
	select {
	case err := <-first:
		t.Error("close passed the held journal", err)
	case err := <-second:
		t.Error("concurrent close did not wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(proceed)
	if err := within(t, prepared, 10*time.Second, "the released prepare did not answer"); err != nil {
		t.Error(err)
	}
	a := within(t, first, 10*time.Second, "close did not finish")
	b := within(t, second, 10*time.Second, "the other close did not finish")
	if a != b || runtime.Close() != a {
		t.Error("callers did not share the one close", a, b)
	}
	if _, err := os.Lstat(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json")); err != nil {
		t.Error(err)
	}
}
