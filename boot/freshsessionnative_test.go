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
		claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
		if claimUnlocked(t, claim) {
			t.Fatal("running session holds no claim")
		}
		if entries, err := os.ReadDir(r.fresh.root.Path); err != nil || len(entries) == 0 {
			t.Fatal("Chat state was not opened under the new session root", err)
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
		if !claimUnlocked(t, claim) {
			t.Fatal("closed runtime retained the claim")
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

// claimUnlocked reports whether an independent open file can take the flock.
func claimUnlocked(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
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
	// The method guard and the drain each verify the claim on their own.
	status, err := methods["core.fresh.status"].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	if err != nil || status.Status != "unknown" || status.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("lost claim still served", status, err)
	}
	drain, err := r.freshSessionMethods()["core.fresh.close"].Handle(context.Background(), desktop.Request{OperationID: "drain-lost", Body: []byte(`{}`)})
	if err != nil || drain.Status != "unknown" || drain.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("lost claim drained", drain, err)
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

// The runtime holds the generation to the wire "id" rule before it reaches the
// claim, which is stricter than the opaque identifier rule of the kernel.
func TestFreshAdmissionRejectsNonWireGenerationBeforeClaim(t *testing.T) {
	for _, generation := range []string{"", "a b", `a"b`, "-a", "é", strings.Repeat("a", 121)} {
		launch, _, _ := recoveryNativeFixture(t)
		launch.StartupMode = "fresh"
		r, err := NewNativeRuntime(context.Background(), launch, generation)
		if r != nil || err == nil || err.Error() != profileFailure(ProfileInvalid).Error() {
			if r != nil {
				_ = r.Close()
			}
			t.Fatal("non-wire generation admitted", generation, err)
		}
		if _, err := os.Lstat(filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")); !os.IsNotExist(err) {
			t.Fatal("non-wire generation reached the claim", err)
		}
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

const (
	freshClaimText = "FRESH_SESSION_CLAIM_UNCONFIRMED"
	freshInputText = "FRESH_SESSION_INPUT_INVALID"
)

var freshLegacyClaims = []string{"chat-handoff.claim", "chat-lifecycle.claim", filepath.Join("chat-results", "chat-results.claim")}

func freshClaimRoot(t *testing.T, legacy ...string) NativeRoot {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "chat")
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range legacy {
		p := filepath.Join(path, name)
		if dir := filepath.Dir(p); dir != path {
			if err = os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err = os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err = unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	return NativeRoot{Path: path, ProfileID: "profile-1", Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}
}

// freshLockFree reports whether an independent open file can take the flock.
func freshLockFree(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

func freshAllFree(t *testing.T, root NativeRoot, names ...string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(root.Path, name)
		if _, err := os.Lstat(p); err == nil && !freshLockFree(t, p) {
			t.Fatal("claim lock retained", name)
		}
	}
}

func freshAcquireRefused(t *testing.T, root NativeRoot, generation string) {
	t.Helper()
	s, err := acquireFreshSession(context.Background(), root, generation)
	if s != nil || err == nil || err.Error() != freshClaimText {
		if s != nil {
			_ = s.close()
		}
		t.Fatalf("want refusal %s, got %v", freshClaimText, err)
	}
}

func freshNothingCreated(t *testing.T, root NativeRoot) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root.Path, "fresh-*", "chat"))
	if err != nil || len(matches) != 0 {
		t.Fatal("refused claim created Chat state", matches, err)
	}
}

func TestFreshClaimOwnsNewChatRootUntilClose(t *testing.T) {
	root := freshClaimRoot(t, freshLegacyClaims...)
	s, err := acquireFreshSession(context.Background(), root, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	id := sha256.Sum256([]byte("generation-1"))
	want := filepath.Join(root.Path, "fresh-"+hex.EncodeToString(id[:]), "chat")
	var st unix.Stat_t
	if err = unix.Lstat(want, &st); err != nil {
		t.Fatal(err)
	}
	if got := s.root; got != (NativeRoot{Path: want, ProfileID: root.ProfileID, Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}) || uint32(st.Mode) != unix.S_IFDIR|0700 {
		t.Fatal("new root differs from the created directory", got)
	}
	claims := append([]string{"fresh-session.claim"}, freshLegacyClaims...)
	for _, name := range claims {
		if freshLockFree(t, filepath.Join(root.Path, name)) {
			t.Fatal("claim not locked", name)
		}
	}
	if err = s.verify(); err != nil {
		t.Fatal(err)
	}
	// A second owner is refused while the claim is held, and takes nothing over.
	freshAcquireRefused(t, root, "generation-2")
	if err = s.verify(); err != nil {
		t.Fatal("refused second owner disturbed the first", err)
	}
	if err = s.close(); err != nil {
		t.Fatal(err)
	}
	if err = s.close(); err != nil {
		t.Fatal("close is not idempotent", err)
	}
	if err = s.verify(); err == nil || err.Error() != freshClaimText {
		t.Fatal("released claim verified", err)
	}
	freshAllFree(t, root, claims...)
	// Generation names are exclusive for ever; another one is admitted.
	freshAcquireRefused(t, root, "generation-1")
	freshAllFree(t, root, claims...)
	next, err := acquireFreshSession(context.Background(), root, "generation-2")
	if err != nil {
		t.Fatal(err)
	}
	if err = next.close(); err != nil {
		t.Fatal(err)
	}
}

func TestFreshClaimNilIsUnconfirmedAndClosesClean(t *testing.T) {
	var s *freshSession
	if err := s.verify(); err == nil || err.Error() != freshClaimText {
		t.Fatal("nil claim verified", err)
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
}

func TestFreshClaimRefusesInvalidInputWithoutEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, in := range map[string]struct {
		ctx        context.Context
		generation string
	}{
		"nil context": {nil, "generation"},
		"cancelled":   {cancelled, "generation"},
		"empty":       {context.Background(), ""},
		"space":       {context.Background(), "a b"},
		"oversized":   {context.Background(), strings.Repeat("a", 121)},
	} {
		t.Run(name, func(t *testing.T) {
			root := freshClaimRoot(t)
			s, err := acquireFreshSession(in.ctx, root, in.generation)
			if s != nil || err == nil || err.Error() != freshInputText {
				t.Fatal("invalid input admitted", err)
			}
			if _, err = os.Lstat(filepath.Join(root.Path, "fresh-session.claim")); !os.IsNotExist(err) {
				t.Fatal("invalid input created a claim", err)
			}
		})
	}
}

func TestFreshClaimReleasesEverythingWhenOneClaimIsBusy(t *testing.T) {
	for _, busy := range append([]string{"fresh-session.claim"}, freshLegacyClaims...) {
		t.Run(filepath.Base(busy), func(t *testing.T) {
			root := freshClaimRoot(t, append([]string{"fresh-session.claim"}, freshLegacyClaims...)...)
			f, err := os.Open(filepath.Join(root.Path, busy))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			freshAcquireRefused(t, root, "generation")
			for _, name := range append([]string{"fresh-session.claim"}, freshLegacyClaims...) {
				if name != busy && !freshLockFree(t, filepath.Join(root.Path, name)) {
					t.Fatal("partially acquired claim retained", name)
				}
			}
			freshNothingCreated(t, root)
		})
	}
}

func TestFreshClaimRefusesUnsafeOriginal(t *testing.T) {
	entry := "fresh-" + strings.Repeat("a", 64)
	for name, change := range map[string]func(*testing.T, *NativeRoot){
		"wrong device": func(_ *testing.T, r *NativeRoot) { r.Device++ },
		"wrong inode":  func(_ *testing.T, r *NativeRoot) { r.Inode++ },
		"wrong owner":  func(_ *testing.T, r *NativeRoot) { r.OwnerUID++ },
		"unclean path": func(_ *testing.T, r *NativeRoot) { r.Path += "/" },
		"linked path": func(t *testing.T, r *NativeRoot) {
			alias := r.Path + "-alias"
			if err := os.Symlink(r.Path, alias); err != nil {
				t.Fatal(err)
			}
			r.Path = alias
		},
		"open root mode": func(t *testing.T, r *NativeRoot) {
			if err := os.Chmod(r.Path, 0755); err != nil {
				t.Fatal(err)
			}
		},
		"hard linked claim": func(t *testing.T, r *NativeRoot) {
			claim := filepath.Join(r.Path, "fresh-session.claim")
			if err := os.WriteFile(claim, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(claim, r.Path+"-second"); err != nil {
				t.Fatal(err)
			}
		},
		"partial legacy claims": func(t *testing.T, r *NativeRoot) {
			if err := os.WriteFile(filepath.Join(r.Path, "chat-handoff.claim"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"unexplained entry": func(t *testing.T, r *NativeRoot) {
			if err := os.WriteFile(filepath.Join(r.Path, "journal"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"short fresh entry": func(t *testing.T, r *NativeRoot) {
			if err := os.Mkdir(filepath.Join(r.Path, entry[:69]), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"over the entry bound": func(t *testing.T, r *NativeRoot) {
			freshEntries(t, r.Path, 1024)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := freshClaimRoot(t)
			original := root
			change(t, &root)
			freshAcquireRefused(t, root, "generation")
			freshAllFree(t, original, "fresh-session.claim", "chat-handoff.claim")
			freshNothingCreated(t, original)
		})
	}
}

func freshEntries(t *testing.T, path string, n int) {
	t.Helper()
	for i := range n {
		if err := os.Mkdir(filepath.Join(path, fmt.Sprintf("fresh-%064d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
}

// The bound counts the claim itself: 1023 earlier sessions plus it are admitted.
func TestFreshClaimAdmitsEarlierSessionsUpToTheBound(t *testing.T) {
	root := freshClaimRoot(t)
	freshEntries(t, root.Path, 1023)
	s, err := acquireFreshSession(context.Background(), root, "generation")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.close(); err != nil {
		t.Fatal(err)
	}
}

func TestFreshClaimVerifyDetectsReplacementAndCloseStillReleases(t *testing.T) {
	move := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Rename(path, path+".retained"); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*testing.T, NativeRoot){
		"replaced root": func(t *testing.T, r NativeRoot) {
			move(t, r.Path)
			if err := os.Mkdir(r.Path, 0700); err != nil {
				t.Fatal(err)
			}
		},
		"re-linked root": func(t *testing.T, r NativeRoot) {
			move(t, r.Path)
			if err := os.Symlink(r.Path+".retained", r.Path); err != nil {
				t.Fatal(err)
			}
		},
		"replaced claim": func(t *testing.T, r NativeRoot) {
			claim := filepath.Join(r.Path, "fresh-session.claim")
			move(t, claim)
			if err := os.WriteFile(claim, nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"second link": func(t *testing.T, r NativeRoot) {
			if err := os.Link(filepath.Join(r.Path, "fresh-session.claim"), r.Path+"-second"); err != nil {
				t.Fatal(err)
			}
		},
		"changed mode": func(t *testing.T, r NativeRoot) {
			if err := os.Chmod(filepath.Join(r.Path, "chat-lifecycle.claim"), 0640); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := freshClaimRoot(t, freshLegacyClaims...)
			s, err := acquireFreshSession(context.Background(), root, "generation")
			if err != nil {
				t.Fatal(err)
			}
			held := append([]*os.File(nil), s.held...)
			change(t, root)
			if err = s.verify(); err == nil || err.Error() != freshClaimText {
				t.Fatal("lost claim verified", err)
			}
			first := s.close()
			if first == nil || first.Error() != freshClaimText {
				t.Fatal("lost claim closed clean", first)
			}
			if again := s.close(); again != first {
				t.Fatal("close outcome changed", again)
			}
			for _, f := range held {
				if _, err := f.Stat(); err == nil {
					t.Fatal("descriptor retained", f.Name())
				}
			}
		})
	}
}

// The race detector fails this if Verify stops taking the claim's mutex.
func TestFreshClaimVerifyIsSafeAgainstClose(t *testing.T) {
	s, err := acquireFreshSession(context.Background(), freshClaimRoot(t), "generation")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s.verify() == nil {
		}
	}()
	if err = s.close(); err != nil {
		t.Fatal(err)
	}
	<-done
}
