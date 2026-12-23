//go:build darwin || linux

package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatjournal "github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/result"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	lifecyclerepo "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	"github.com/legrch/farol/pkg/profile"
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
		scope := processsvc.ConnectorReservationScope{Host: computerrepo.ConnectorHost{ProfileID: launch.Profile.ProfileID, BackendGeneration: "old-backend", BuildID: "old-build", RuntimeID: "old-runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, CallID: "old-call", ComputerGeneration: 1, Generation: 1}
		reservation, err := journal.ConnectorProcessReservation(scope)
		if err != nil {
			t.Fatal(err)
		}
		intent := processsvc.Intent{OperationID: "interrupted-shell-write", Binding: computerpeer.TaskBinding{Identity: authority.Identity{OwnerID: launch.OwnerID, SessionID: "old-session", TaskID: "old-task", TaskEpoch: 1}, ParticipantID: "old-participant", TurnID: "old-turn"}, Seal: processsvc.Seal{Write: true, Digest: strings.Repeat("a", 64), WorkspaceID: "old-workspace", Root: workspace, Cwd: workspace, RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}, Deadline: time.Unix(1900000000, 0)}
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
		r, err := NewNativeRuntime(context.Background(), launch, fmt.Sprintf("fresh-writable-%d", n), BuildID)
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
		withDeliveryStore(t, r, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: uint64(generation)}}})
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
			r, err := NewNativeRuntime(context.Background(), launch, "fresh-idle-settings", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// Saved Settings/consent is an explicit fixture, not a host RPC.
			withDeliveryStore(t, r, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 2}}})
			if fenced {
				// A read the host took and never answered is an unknown answer:
				// it fences the exchange. Taking the command first keeps the
				// cancellation from preceding the submission.
				lost, abandon := context.WithCancel(context.Background())
				defer abandon()
				answered := make(chan error, 1)
				go func() {
					_, err := r.settingsStore.Load(lost)
					answered <- err
				}()
				out, err := settingsStoreNext(context.Background(), r)
				if err != nil || out.Status != "ok" || string(out.Data) == "{}" {
					t.Fatal("host did not take the read", out, err)
				}
				abandon()
				if <-answered == nil {
					t.Fatal("unanswered read settled")
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- pollSettingsStore(ctx, r)
			}()
			closed := nativeSettingsCall(t, r, "core.fresh.close", "close-idle-settings", wire.CoreFreshClose{})
			if fenced {
				if closed.Status != "unknown" {
					t.Fatal("fenced exchange reported drained", closed)
				}
				again := nativeSettingsCall(t, r, "core.fresh.close", "close-after-failure", wire.CoreFreshClose{})
				if again.Status != "refused" || again.Code != "FRESH_SESSION_CLOSE_REFUSED" {
					t.Fatal("failed drain became retryable", again)
				}
				return
			}
			if closed.Status != "ok" {
				t.Fatal("current fresh drain failed", closed)
			}
			// Only a quiesced exchange answers a new poll at once and empty.
			bounded, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			if pollSettingsStore(bounded, r) != nil || bounded.Err() != nil {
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

func settingsStoreNext(ctx context.Context, r *nativeRuntime) (*desktop.Outcome, error) {
	body := json.RawMessage(fmt.Sprintf(`{"deadlineMillis":"%d"}`, time.Now().Add(5*time.Second).UnixMilli()))
	return r.settingsStore.Methods()["computer.settings.store.next"].Handle(ctx, desktop.Request{Body: body})
}

// pollSettingsStore is one host poll that must end without a command.
func pollSettingsStore(ctx context.Context, r *nativeRuntime) error {
	out, err := settingsStoreNext(ctx, r)
	if err != nil || out.Status != "ok" || string(out.Data) != "{}" {
		return fmt.Errorf("unexpected Settings poll answer %+v %v", out, err)
	}
	return nil
}

// Disposable native stores only, with no Electron, provider, Shell, process
// cleanup or real-profile admission. Existing UNKNOWN bytes remain historical.
func TestFreshSessionRetainsHistoryWithoutPreviousRetirement(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode = "fresh"
	for _, gen := range []string{"fresh-a", "fresh-b"} {
		r, err := NewNativeRuntime(context.Background(), launch, gen, BuildID)
		if err != nil {
			t.Fatal(err)
		}
		if r.retirement != nil || r.fresh == nil || r.mutations != nil || r.ingress.processes != nil {
			t.Fatal("fresh run gained previous retirement or unqualified mutation/process authority")
		}
		claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
		if claimUnlocked(t, claim) {
			t.Fatal("running session holds no claim")
		}
		if entries, err := os.ReadDir(r.fresh.Root().Path); err != nil || len(entries) == 0 {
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
	if r, err := NewNativeRuntime(context.Background(), launch, "ordinary-unconfirmed", BuildID); r != nil || err == nil {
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

// The fresh start of the launch root comes before this start creates anything: a
// member that stays refuses it with the profile untouched, and one that is just
// leaving is waited for.
func TestFreshSessionTakesTheLaunchRootBeforeItCreatesAnything(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	launch.StartupMode = "fresh"
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = errors.Join(os.Chmod(state, 0o700), os.MkdirAll(computerAuthority(state), 0o700))
	}
	if err != nil {
		t.Fatal(err)
	}
	launch.StateDirectory = state
	markers, err := lifecyclerepo.New(computerAuthority(state))
	if err != nil {
		t.Fatal(err)
	}
	member, err := markers.Lock(context.Background(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	before := recoverySnapshot(t, launch.Profile.Root)
	if r, err := NewNativeRuntime(context.Background(), launch, "beside-a-member", BuildID); r != nil || err == nil {
		t.Fatal("started beside a living member", err)
	}
	if after := recoverySnapshot(t, launch.Profile.Root); !maps.Equal(before, after) {
		t.Fatal("a refused start created something")
	}
	released := make(chan error, 1)
	time.AfterFunc(300*time.Millisecond, func() { released <- member.Release() })
	r, err := NewNativeRuntime(context.Background(), launch, "after-a-member", BuildID)
	if err != nil {
		t.Fatal("a member that was leaving failed the start", err)
	}
	if err := errors.Join(<-released, r.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestFreshSessionAbandonedGenerationIsNeverReopened(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode = "fresh"
	first, err := NewNativeRuntime(context.Background(), launch, "abandoned-session", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	abandoned := recoverySnapshot(t, launch.Profile.Root)
	if repeated, err := NewNativeRuntime(context.Background(), launch, "abandoned-session", BuildID); repeated != nil || err == nil {
		if repeated != nil {
			_ = repeated.Close()
		}
		t.Fatal("same generation was reopened")
	}
	next, err := NewNativeRuntime(context.Background(), launch, "independent-session", BuildID)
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
	if r, err := NewNativeRuntime(context.Background(), launch, "competing", BuildID); r != nil || err == nil {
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
	if r, err := NewNativeRuntime(context.Background(), launch, "busy-chat", BuildID); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("old Chat owner admitted")
	}
	if err = fd.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewNativeRuntime(context.Background(), launch, "new-chat", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	if err = os.Rename(original, original+".retained"); err != nil {
		t.Fatal(err)
	}
	if err = r.fresh.Verify(); err == nil {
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
			if r, err := NewNativeRuntime(context.Background(), launch, "unsafe-original", BuildID); r != nil || err == nil {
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
		r, err := NewNativeRuntime(context.Background(), launch, generation, BuildID)
		if r != nil || err == nil || err.Error() != profile.Fail(profile.Invalid).Error() {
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
			r, err := NewNativeRuntime(context.Background(), launch, "contradictory-fresh", BuildID)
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

// claimDroppingStore loses the session claim while the drain reads Settings.
type claimDroppingStore struct {
	*deliveryStoreFixture
	drop func()
}

func (s claimDroppingStore) Load(ctx context.Context) (delivery.Snapshot, error) {
	s.drop()
	return s.deliveryStoreFixture.Load(ctx)
}

// A claim lost while the drain ran leaves the drain unconfirmed: the claim is
// verified again after the last step, not only before the first.
func TestFreshSessionClaimLostDuringDrainIsNotReportedDrained(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	launch.StartupMode, launch.SettingsMutations = "fresh", true
	r, err := NewNativeRuntime(context.Background(), launch, "fresh-dropped-claim", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	dropped := false
	withDeliveryStore(t, r, claimDroppingStore{&deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 2}}}, func() {
		if !dropped {
			dropped = true
			if err := os.Rename(claim, claim+".retained"); err != nil {
				t.Error(err)
			}
		}
	}})
	// The drain itself, without the method guard that verifies the claim too.
	out, err := r.freshSessionMethods()["core.fresh.close"].Handle(context.Background(), desktop.Request{OperationID: "drain-dropped", Body: []byte(`{}`)})
	if err != nil || !dropped || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("dropped claim reported drained", dropped, out, err)
	}
	if !r.browser.State().Quiesced {
		t.Fatal("the drain did not reach its last step")
	}
	if err := r.Close(); err == nil {
		t.Fatal("lost claim close reported clean")
	}
}

// The guarded routes of a fresh session refuse as soon as Close starts, while
// the session still holds its claim.
func TestFreshSessionRoutesRefuseFromTheStartOfClose(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	launch.StartupMode = "fresh"
	r, err := NewNativeRuntime(context.Background(), launch, "fresh-closing", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	active := make(chan struct{})
	release := sync.OnceFunc(func() { close(active) })
	defer release()
	owner := stageinfra.Fixture{Active: active}.Owner()
	r.stageOwner = owner
	methods, err := r.Methods()
	if err != nil {
		t.Fatal(err)
	}
	status := func() *desktop.Outcome {
		t.Helper()
		out, err := methods["core.fresh.status"].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := status(); out.Status != "ok" {
		t.Fatal("open session refused its status", out)
	}
	closed := make(chan error, 1)
	go func() { closed <- r.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for !stageinfra.FixtureClosing(owner) {
		if time.Now().After(deadline) {
			t.Fatal("close did not reach the stage owner")
		}
		time.Sleep(time.Millisecond)
	}
	if err := r.fresh.Verify(); err != nil {
		t.Fatal("claim released before the stage owner", err)
	}
	if out := status(); out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("closing session still served", out)
	}
	release()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

// The three ordinary Chat owners of one process share the root, and a fresh
// session starts beside none of them and creates nothing.
func TestFreshSessionRefusesBesideThreeOrdinaryOwnersOfOneProcess(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	var up, st unix.Stat_t
	if err = unix.Lstat(parent, &up); err != nil {
		t.Fatal(err)
	}
	if err = unix.Lstat(chat, &st); err != nil {
		t.Fatal(err)
	}
	root := profile.Root{Path: chat, ProfileID: "profile", Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}
	ctx := context.Background()
	handoffs, err := handoffrepo.New(ctx, handoffrepo.RootsOf(profile.Binding{ProfileID: "profile", Root: parent, Device: uint64(up.Dev), Inode: uint64(up.Ino)}, root, chathandoff.RecordValidator{}))
	if err != nil {
		t.Fatal(err)
	}
	defer handoffs.Close()
	journal, err := chatrepo.New(ctx, chatrepo.Root{Path: chat, ProfileID: "profile", Device: root.Device, Inode: root.Inode, OwnerUID: root.OwnerUID}, chatrepo.Limits{Bytes: 1048576, Records: 4096})
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	results, err := result.NewNative(ctx, ctx, result.Root{Path: chat, ProfileID: "profile", Identity: chatjournal.Root{Device: root.Device, Inode: root.Inode, OwnerUID: root.OwnerUID}}, chatjournal.Scope{ProfileID: "profile", BackendGeneration: "generation"}, result.TextLimits(), "create")
	if err != nil {
		t.Fatal(err)
	}
	defer results.Close()
	if s, err := fresh.Acquire(ctx, root, "generation"); s != nil || err == nil {
		t.Fatal("fresh session admitted beside ordinary owners", err)
	}
	if _, err = os.Lstat(filepath.Join(chat, "fresh-session.claim")); !os.IsNotExist(err) {
		t.Fatal("refused session created its claim", err)
	}
}
