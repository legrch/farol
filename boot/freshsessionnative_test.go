//go:build darwin

package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/modules/computer/domain/authority"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

// Native journal/filesystem and real Go delivery policy, with an explicit
// Settings-store/consent fixture. Separate OS-process framing is tested by the
// read-only CLI journey; this does not claim real Electron/MCP/Shell acceptance.
func TestFreshSessionWritableReopenRetainsOriginalUnknown(t *testing.T) {
	testFreshSessionWritableReopen(t, false)
}

func TestFreshSessionWriteReservationWithoutTerminalKeepsWritableReopenAndHistory(t *testing.T) {
	testFreshSessionWritableReopen(t, true)
}

func testFreshSessionWritableReopen(t *testing.T, interruptedProcess bool) {
	t.Helper()
	launch, workspace, _ := recoveryNativeFixture(t)
	if interruptedProcess {
		// Canonical reservation in actual private storage, without spawning a
		// process or inventing an exit/cleanup receipt for the old operation.
		computer := filepath.Join(launch.Profile.Root, "computer")
		var root unix.Stat_t
		if err := unix.Lstat(computer, &root); err != nil {
			t.Fatal(err)
		}
		journal, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: computer, Device: uint64(root.Dev), Inode: root.Ino, OwnerUID: root.Uid})
		if err != nil {
			t.Fatal(err)
		}
		defer journal.Close()
		scope := processsvc.ConnectorReservationScope{Host: computerport.ConnectorHost{ProfileID: launch.Profile.ProfileID, BackendGeneration: "old-backend", BuildID: "old-build", RuntimeID: "old-runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, CallID: "old-call", ComputerGeneration: 1, Generation: 1}
		reservation, err := journal.ConnectorProcessReservation(scope)
		if err != nil {
			t.Fatal(err)
		}
		intent := processsvc.Intent{OperationID: "interrupted-shell-write", Binding: computerport.TaskBinding{Identity: authority.Identity{OwnerID: launch.OwnerID, SessionID: "old-session", TaskID: "old-task", TaskEpoch: 1}, ParticipantID: "old-participant", TurnID: "old-turn"}, Seal: processsvc.Seal{Write: true, Digest: strings.Repeat("a", 64), WorkspaceID: "old-workspace", Root: workspace, Cwd: workspace, RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}, Deadline: time.Unix(1900000000, 0)}
		receipt, err := reservation.Reserve(context.Background(), intent)
		if err != nil || receipt == nil || receipt.Status != processsvc.Reserved {
			t.Fatal("old write reservation missing", err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
	}
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode, launch.SettingsMutations = "fresh", true
	for n := 0; n < 2; n++ {
		r, err := NewNativeRuntime(context.Background(), launch, fmt.Sprintf("fresh-writable-%d", n))
		if err != nil {
			t.Fatal(err)
		}
		if r.retirement != nil || r.mutations == nil {
			t.Fatal("fresh native mutation composition unavailable")
		}
		methods, err := r.Methods()
		if err != nil {
			t.Fatal(err)
		}
		status, err := methods["core.fresh.status"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
		var observed wire.CoreFreshStatus
		if err != nil || status == nil || status.Status != "ok" || json.Unmarshal(status.Data, &observed) != nil || observed.InterruptedCommand != interruptedProcess {
			t.Fatal("fresh history observation missing or promoted to cleanup", status, err)
		}
		generation := n + 2
		r.settingsDelivery.store = &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: uint64(generation)}}}
		publication := nativeSettingsPublication(t, r, workspace, generation)
		name := fmt.Sprintf("new-canary-%d.txt", n)
		if err := os.WriteFile(filepath.Join(workspace, name), []byte("before"), 0600); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte("before"))
		request := wire.ComputerSettingsEditRequest{Publication: publication, WorkspaceId: "00000000-0000-4000-8000-000000000004", RelativePath: name, ExpectedSHA256: hex.EncodeToString(hash[:]), Edits: []wire.ComputerTextEdit{{OldText: "before", NewText: "after"}}}
		out := nativeSettingsCall(t, r, "computer.settings.delivery.apply", fmt.Sprintf("00000000-0000-4000-8000-%012d", n+1000), wire.SettingsDeliveryApply{DeadlineMillis: fmt.Sprint(time.Now().Add(10 * time.Second).UnixMilli()), Request: request})
		var offered wire.SettingsDeliveryResult
		if out.Status != "ok" || json.Unmarshal(out.Data, &offered) != nil || offered.Result == nil || offered.Result.Phase != "completed" || offered.Result.Publication != "durable" || offered.ReceiptId == nil {
			t.Fatalf("fresh real mutation receipt unavailable: %#v", out)
		}
		data, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil || string(data) != "after" {
			t.Fatal("new file edit did not execute exactly once", err)
		}
		ack := nativeSettingsCall(t, r, "computer.settings.delivery.ack", fmt.Sprintf("new-ack-%d", n), wire.SettingsDeliveryACK{DeadlineMillis: fmt.Sprint(time.Now().Add(10 * time.Second).UnixMilli()), ReceiptId: *offered.ReceiptId, Pending: offered.Pending})
		if ack.Status != "ok" {
			t.Fatal("current delivery ACK unconfirmed", ack)
		}
		closed := nativeSettingsCall(t, r, "core.fresh.close", "close-current", wire.CoreFreshClose{})
		if closed.Status != "ok" || r.Close() != nil {
			t.Fatal("current fresh drain failed", closed)
		}
		after := recoverySnapshot(t, launch.Profile.Root)
		for key, original := range before {
			// New canary publication intentionally changes this directory's
			// version. Every pre-existing file and journal stays exact.
			if key == "/workspace" {
				continue
			}
			if after[key] != original {
				t.Fatal("fresh write/reopen changed original UNKNOWN or history", key)
			}
		}
	}
}

// A signed-out packaged host still has an idle reciprocal Settings poll.
// Fresh drain must wake it normally before the host closes the inherited pipe.
func TestFreshSessionQuiescesSettingsPollingBeforeDrainReply(t *testing.T) {
	for _, fenced := range []bool{false, true} {
		t.Run(fmt.Sprint("fenced-", fenced), func(t *testing.T) {
			launch, _, _ := recoveryNativeFixture(t)
			launch.StartupMode, launch.SettingsMutations = "fresh", true
			r, err := NewNativeRuntime(context.Background(), launch, "fresh-idle-settings")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// Saved Settings/consent is an explicit fixture, not a host RPC.
			r.settingsDelivery.store = &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 2}}}
			if fenced {
				r.settingsStore.fence()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				command, err := r.settingsStore.next(ctx, uint64(time.Now().Add(5*time.Second).UnixMilli()))
				if command != nil {
					done <- fmt.Errorf("unexpected Settings command")
					return
				}
				done <- err
			}()
			closed := nativeSettingsCall(t, r, "core.fresh.close", "close-idle-settings", wire.CoreFreshClose{})
			if fenced {
				if closed.Status != "unknown" {
					t.Fatal("fenced exchange reported drained", closed)
				}
				return
			}
			if closed.Status != "ok" {
				t.Fatal("current fresh drain failed", closed)
			}
			quiesced := r.settingsStore.queue.State().Quiesced
			if !quiesced {
				t.Fatal("drained reply left the reciprocal Settings poll active")
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal("poll lost instead of quiesced", err)
				}
			case <-time.After(time.Second):
				t.Fatal("quiesced Settings poll did not complete")
			}
		})
	}
}

// Disposable native stores only, with no Electron, provider, Shell, process
// cleanup or real-profile admission. Existing UNKNOWN bytes remain historical.
func TestFreshSessionRetainsHistoryWithoutPreviousRetirement(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode = "fresh"
	for _, gen := range []string{"fresh-a", "fresh-b"} {
		r, err := NewNativeRuntime(context.Background(), launch, gen)
		if err != nil {
			t.Fatal(err)
		}
		if r.retirement != nil || r.fresh == nil || r.mutations != nil || r.connector.processes != nil {
			t.Fatal("fresh run gained previous retirement or unqualified mutation/process authority")
		}
		methods, err := r.Methods()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := methods["core.retirement.prepare"]; ok {
			t.Fatal("old retirement route exposed")
		}
		out, err := methods["core.fresh.close"].Handle(context.Background(), desktop.Request{OperationID: "close-current", Body: []byte(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		again, _ := r.Methods()
		repeated, err := again["core.fresh.close"].Handle(context.Background(), desktop.Request{OperationID: "second-close", Body: []byte(`{}`)})
		if err != nil || repeated.Status != "refused" {
			t.Fatal("fresh drain was admitted twice", repeated, err)
		}
		if err = r.Close(); err != nil {
			t.Fatal(err)
		}
		after := recoverySnapshot(t, launch.Profile.Root)
		for key, value := range before {
			if after[key] != value {
				t.Fatalf("historical state changed: %s", key)
			}
		}
	}
	// The ordinary consumed-journal path still refuses missing previous drain.
	launch.StartupMode = "normal"
	if r, err := NewNativeRuntime(context.Background(), launch, "ordinary-unconfirmed"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("previous retirement guard weakened")
	}
}

func TestFreshSessionAbandonedGenerationIsNeverReopened(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode = "fresh"
	first, err := NewNativeRuntime(context.Background(), launch, "abandoned-session")
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	abandoned := recoverySnapshot(t, launch.Profile.Root)
	if repeated, err := NewNativeRuntime(context.Background(), launch, "abandoned-session"); repeated != nil || err == nil {
		if repeated != nil {
			_ = repeated.Close()
		}
		t.Fatal("same generation was reopened")
	}
	next, err := NewNativeRuntime(context.Background(), launch, "independent-session")
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Close(); err != nil {
		t.Fatal(err)
	}
	after := recoverySnapshot(t, launch.Profile.Root)
	for key, value := range before {
		if after[key] != value {
			t.Fatal("original history changed", key)
		}
	}
	for key, value := range abandoned {
		if after[key] != value {
			t.Fatal("abandoned generation changed", key)
		}
	}
}

func TestFreshSessionRefusesCurrentOwner(t *testing.T) {
	launch, old := retirementStorageFixture(t, true)
	defer old.Close()
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StoreMode = "open"
	launch.StartupMode = "fresh"
	launch.SettingsMutations = false
	if r, err := NewNativeRuntime(context.Background(), launch, "competing"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("active owner admitted")
	}
	after := recoverySnapshot(t, launch.Profile.Root)
	for key, value := range before {
		if after[key] != value {
			t.Fatal("conflict mutated historical state", key)
		}
	}
}

func TestFreshSessionRefusesIndependentChatOwnerAndLostClaim(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	claim := filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.claim")
	fd, err := os.Open(claim)
	if err != nil {
		t.Fatal(err)
	}
	if err = unix.Flock(int(fd.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	launch.StartupMode = "fresh"
	if r, err := NewNativeRuntime(context.Background(), launch, "busy-chat"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("old Chat owner admitted")
	}
	if err = fd.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewNativeRuntime(context.Background(), launch, "new-chat")
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	if err = os.Rename(original, original+".retained"); err != nil {
		t.Fatal(err)
	}
	if err = r.fresh.verify(); err == nil {
		t.Fatal("lost current claim accepted")
	}
	methods, _ := r.Methods()
	out, err := methods["core.fresh.close"].Handle(context.Background(), desktop.Request{OperationID: "close-lost", Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" {
		t.Fatal(out, err)
	}
	if err = r.Close(); err == nil {
		t.Fatal("lost claim close reported clean")
	}
}

func TestFreshSessionRefusesUnsafeOrPartialOriginalClaims(t *testing.T) {
	for _, kind := range []string{"partial", "mode", "symlink", "root-mode"} {
		t.Run(kind, func(t *testing.T) {
			launch, _, _ := recoveryNativeFixture(t)
			root := filepath.Join(launch.Profile.Root, "chat")
			claim := filepath.Join(root, "chat-lifecycle.claim")
			switch kind {
			case "partial":
				if err := os.Rename(claim, claim+".retained"); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(claim, 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Rename(claim, claim+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(claim+".retained", claim); err != nil {
					t.Fatal(err)
				}
			case "root-mode":
				if err := os.Chmod(root, 0755); err != nil {
					t.Fatal(err)
				}
			}
			var before map[string]string
			if kind != "symlink" {
				before = recoverySnapshot(t, launch.Profile.Root)
			}
			launch.StartupMode = "fresh"
			if r, err := NewNativeRuntime(context.Background(), launch, "unsafe-original"); r != nil || err == nil {
				if r != nil {
					_ = r.Close()
				}
				t.Fatal("unsafe original claims admitted")
			}
			if kind == "symlink" {
				if target, err := os.Readlink(claim); err != nil || target != claim+".retained" {
					t.Fatal("symlink was repaired", target, err)
				}
			} else {
				after := recoverySnapshot(t, launch.Profile.Root)
				for key, value := range before {
					if after[key] != value {
						t.Fatal("unsafe historical bytes changed", key)
					}
				}
			}
			matches, err := filepath.Glob(filepath.Join(root, "fresh-*", "chat"))
			if err != nil || len(matches) != 0 {
				t.Fatal("unsafe claims allowed new Chat state", matches, err)
			}
		})
	}
}

func TestFreshAdmissionRejectsContradictionsWithoutChangingHistory(t *testing.T) {
	for name, change := range map[string]func(*NativeLaunch){
		"previous-drain": func(l *NativeLaunch) { l.PreviousHostDrainConfirmed = true },
		"missing-host":   func(l *NativeLaunch) { l.HostLifetimeID = "" },
		"missing-child":  func(l *NativeLaunch) { l.ChildLaunchID = "" },
		"codex-read":     func(l *NativeLaunch) { l.CodexRead = &NativeCodexReadSelection{} },
	} {
		t.Run(name, func(t *testing.T) {
			launch, _, _ := recoveryNativeFixture(t)
			before := recoverySnapshot(t, launch.Profile.Root)
			launch.StartupMode = "fresh"
			change(&launch)
			r, err := NewNativeRuntime(context.Background(), launch, "contradictory-fresh")
			if r != nil || err == nil {
				if r != nil {
					_ = r.Close()
				}
				t.Fatal("contradictory fresh selection admitted")
			}
			after := recoverySnapshot(t, launch.Profile.Root)
			for key, value := range before {
				if after[key] != value {
					t.Fatal("refused selection changed historical state", key)
				}
			}
			if _, err := os.Lstat(filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")); !os.IsNotExist(err) {
				t.Fatal("contradictory selection reached fresh claim creation", err)
			}
		})
	}
}

// Session-directory retention: a fresh start prunes closed directories, and
// no failure of that pruning ever blocks the start.
func seedFreshSessions(t *testing.T, chatRoot string, count int, age time.Duration, label string) {
	t.Helper()
	when := time.Now().Add(-age)
	for n := 0; n < count; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", label, n)))
		dir := filepath.Join(chatRoot, "fresh-"+hex.EncodeToString(sum[:]))
		chat := filepath.Join(dir, "chat")
		if err := os.MkdirAll(chat, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(chat, "journal")
		if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{file, chat, dir} {
			if err := os.Chtimes(p, when, when); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func freshSessionCount(t *testing.T, chatRoot string) int {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(chatRoot, "fresh-*"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range matches {
		if info, err := os.Lstat(m); err == nil && info.IsDir() {
			n++
		}
	}
	return n
}

func startFreshSession(t *testing.T, launch NativeLaunch, generation string) error {
	t.Helper()
	launch.StoreMode, launch.StartupMode, launch.SettingsMutations = "open", "fresh", false
	r, err := NewNativeRuntime(context.Background(), launch, generation)
	if err != nil {
		return err
	}
	return r.Close()
}

func TestFreshSessionRetentionPrunesPastTheOldWall(t *testing.T) {
	launch, old := retirementStorageFixtureAt(t, false, true)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	chatRoot := filepath.Join(launch.Profile.Root, "chat")
	seedFreshSessions(t, chatRoot, 1025, 40*24*time.Hour, "old")
	// Old code refuses above 1,024 entries; retention takes the 256-rename batch first.
	if err := startFreshSession(t, launch, "past-wall"); err != nil {
		t.Fatal("1,025 old directories blocked the start", err)
	}
	if n := freshSessionCount(t, chatRoot); n != 1025-256+1 {
		t.Fatal("expected one batch of 256 removed and the new directory", n)
	}
	// The next start removes the first run directory under its own bound.
	state := filepath.Dir(launch.Profile.Root)
	first, err := filepath.Glob(filepath.Join(state, "retention", "sessions", "run-*"))
	if err != nil || len(first) != 1 {
		t.Fatal("expected one run directory after the first start", first, err)
	}
	if err := startFreshSession(t, launch, "past-wall-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(first[0]); !os.IsNotExist(err) {
		t.Fatal("run directory not removed by the next start", err)
	}
}

// A pruned generation is refused exactly like an existing one: the exclusive
// creation guard survives pruning through a tombstone.
func TestFreshSessionRetentionNeverReusesAPrunedGeneration(t *testing.T) {
	launch, old := retirementStorageFixtureAt(t, false, true)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	chatRoot := filepath.Join(launch.Profile.Root, "chat")
	id := sha256.Sum256([]byte("reused-generation"))
	existing := filepath.Join(chatRoot, "fresh-"+hex.EncodeToString(id[:]))
	if err := os.MkdirAll(filepath.Join(existing, "chat"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := startFreshSession(t, launch, "reused-generation"); err == nil {
		t.Fatal("an existing generation was reused")
	}
	when := time.Now().Add(-40 * 24 * time.Hour)
	for _, p := range []string{filepath.Join(existing, "chat"), existing} {
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	// This start prunes it; the generation must stay refused afterwards.
	if err := startFreshSession(t, launch, "another-generation"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(existing); !os.IsNotExist(err) {
		t.Fatal("old generation was not pruned", err)
	}
	if err := startFreshSession(t, launch, "reused-generation"); err == nil {
		t.Fatal("a pruned generation was reused")
	}
}

func TestFreshSessionRetentionNeverFollowsASymlinkedStaging(t *testing.T) {
	launch, old := retirementStorageFixtureAt(t, false, true)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	victim := filepath.Join(outside, "run-victim", "keep")
	if err := os.MkdirAll(victim, 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Dir(launch.Profile.Root)
	if err := os.Symlink(outside, filepath.Join(state, "retention")); err != nil {
		t.Fatal(err)
	}
	seedFreshSessions(t, filepath.Join(launch.Profile.Root, "chat"), 3, 40*24*time.Hour, "link")
	// Tombstone state that cannot be trusted fails closed: the start is refused
	// like a reused generation. Nothing outside the profile is touched.
	if err := startFreshSession(t, launch, "symlinked"); err == nil {
		t.Fatal("an escaping tombstone path was trusted")
	}
	if _, err := os.Lstat(victim); err != nil {
		t.Fatal("pruning deleted outside the profile", err)
	}
	if n := freshSessionCount(t, filepath.Join(launch.Profile.Root, "chat")); n != 3 {
		t.Fatal("pruned through a symlink", n)
	}
}

func TestFreshSessionRetentionValues(t *testing.T) {
	for name, tc := range map[string]struct {
		count     int
		age       time.Duration
		remaining int
	}{
		"inside the one-day floor nothing goes": {600, 12 * time.Hour, 600},
		"under the trigger nothing goes":        {511, 5 * 24 * time.Hour, 511},
		"over the trigger goes down to 384":     {600, 5 * 24 * time.Hour, 384},
		"older than 30 days goes at any count":  {100, 31 * 24 * time.Hour, 0},
	} {
		t.Run(name, func(t *testing.T) {
			launch, old := retirementStorageFixtureAt(t, false, true)
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			chatRoot := filepath.Join(launch.Profile.Root, "chat")
			seedFreshSessions(t, chatRoot, tc.count, tc.age, "values")
			if err := startFreshSession(t, launch, "values"); err != nil {
				t.Fatal(err)
			}
			if n := freshSessionCount(t, chatRoot); n != tc.remaining+1 {
				t.Fatal("unexpected retained count", n, tc.remaining+1)
			}
		})
	}
	t.Run("old ones go while young ones stay", func(t *testing.T) {
		launch, old := retirementStorageFixtureAt(t, false, true)
		if err := old.Close(); err != nil {
			t.Fatal(err)
		}
		chatRoot := filepath.Join(launch.Profile.Root, "chat")
		seedFreshSessions(t, chatRoot, 100, 31*24*time.Hour, "aged")
		seedFreshSessions(t, chatRoot, 450, 2*time.Hour, "young")
		if err := startFreshSession(t, launch, "mixed"); err != nil {
			t.Fatal(err)
		}
		if n := freshSessionCount(t, chatRoot); n != 450+1 {
			t.Fatal("expected only the young directories and the new one", n)
		}
	})
}

func TestFreshSessionRetentionNeverBlocksAStart(t *testing.T) {
	for _, kind := range []string{"stray-run", "crash-after-rename", "failed-rename", "mutation-class"} {
		t.Run(kind, func(t *testing.T) {
			launch, old := retirementStorageFixtureAt(t, false, true)
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			chatRoot := filepath.Join(launch.Profile.Root, "chat")
			state := filepath.Dir(launch.Profile.Root)
			sessions := filepath.Join(state, "retention", "sessions")
			seedFreshSessions(t, chatRoot, 600, 5*24*time.Hour, kind)
			if err := os.MkdirAll(sessions, 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "stray-run":
				// A run directory with unreadable content: deleted or ignored, never blocking.
				if err := os.MkdirAll(filepath.Join(sessions, "run-stray", "nested"), 0700); err != nil {
					t.Fatal(err)
				}
			case "crash-after-rename":
				// A directory already renamed out of the original, run directory left behind.
				moved := filepath.Join(sessions, "run-crashed")
				if err := os.Mkdir(moved, 0700); err != nil {
					t.Fatal(err)
				}
				seedFreshSessions(t, moved, 3, 5*24*time.Hour, "moved")
				if err := os.Mkdir(filepath.Join(sessions, "pruned"), 0700); err != nil {
					t.Fatal(err)
				}
				for n := 0; n < 3; n++ {
					sum := sha256.Sum256([]byte(fmt.Sprintf("moved-%d", n)))
					if err := os.WriteFile(filepath.Join(sessions, "pruned", hex.EncodeToString(sum[:])), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "failed-rename":
				// Staging is not writable: pruning aborts, the start still succeeds under the wall.
				if err := os.Chmod(sessions, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(sessions, 0700)
			case "mutation-class":
				stray := filepath.Join(state, "retention", "mutations", "run-stray")
				if err := os.MkdirAll(stray, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := startFreshSession(t, launch, "never-blocks"); err != nil {
				t.Fatal("session retention blocked the start", err)
			}
			switch kind {
			case "failed-rename":
				if n := freshSessionCount(t, chatRoot); n != 601 {
					t.Fatal("a failed prune changed the directories", n)
				}
			case "crash-after-rename":
				if _, err := os.Lstat(filepath.Join(sessions, "run-crashed")); !os.IsNotExist(err) {
					t.Fatal("leftover run directory kept", err)
				}
			case "mutation-class":
				if _, err := os.Lstat(filepath.Join(state, "retention", "mutations", "run-stray")); err != nil {
					t.Fatal("session retention touched the mutation class", err)
				}
			}
			if kind == "stray-run" {
				// A foreign entry in a run directory stops pruning for the start, never the start.
				if n := freshSessionCount(t, chatRoot); n != 601 {
					t.Fatal("foreign run content did not stop pruning", n)
				}
			} else if kind != "failed-rename" {
				if n := freshSessionCount(t, chatRoot); n != 384+1 {
					t.Fatal("expected pruning down to the target", n)
				}
			}
		})
	}
}
