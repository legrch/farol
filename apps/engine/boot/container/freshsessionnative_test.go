//go:build darwin || linux

package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"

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
		scope := processdomain.ConnectorScope{Host: connector.Host{ProfileID: launch.Profile.ProfileID, BackendGeneration: "old-backend", BuildID: "old-build", RuntimeID: "old-runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, CallID: "old-call", ComputerGeneration: 1, Generation: 1}
		reservation, err := journal.ConnectorProcessReservation(scope)
		if err != nil {
			t.Fatal(err)
		}
		intent := processdomain.Intent{OperationID: "interrupted-shell-write", Binding: authority.Binding{Identity: authority.Identity{OwnerID: launch.OwnerID, SessionID: "old-session", TaskID: "old-task", TaskEpoch: 1}, ParticipantID: "old-participant", TurnID: "old-turn"}, Seal: processsvc.Seal{Write: true, Digest: strings.Repeat("a", 64), WorkspaceID: "old-workspace", Root: workspace, Cwd: workspace, RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}, Deadline: time.Unix(1900000000, 0)}
		receipt, err := reservation.Reserve(context.Background(), intent)
		if err != nil || receipt == nil || receipt.Status != repo.Reserved {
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
		if r.chat().retirement != nil || r.computer().mutations == nil {
			t.Fatal("fresh native mutation composition unavailable")
		}
		methods, err := r.Methods()
		if err != nil {
			t.Fatal(err)
		}
		status, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{}`)})
		var observed wire.CoreFreshStatus
		if err != nil || status == nil || status.Status != "ok" || json.Unmarshal(status.Data, &observed) != nil || observed.InterruptedCommand != interruptedProcess {
			t.Fatal("fresh history observation missing or promoted to cleanup", status, err)
		}
		generation := n + 2
		withDeliveryStore(t, r, &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: uint64(generation)}}})
		publication := nativeSettingsPublication(t, r, workspace, generation)
		name := fmt.Sprintf("new-canary-%d.txt", n)
		if err := os.WriteFile(filepath.Join(workspace, name), []byte("before"), 0600); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte("before"))
		request := wire.ComputerSettingsEditRequest{Publication: publication, WorkspaceId: "00000000-0000-4000-8000-000000000004", RelativePath: name, ExpectedSHA256: hex.EncodeToString(hash[:]), Edits: []wire.ComputerTextEdit{{OldText: "before", NewText: "after"}}}
		owner := deliveryRoot{owner: r.computer().settingsDelivery}
		out, err := owner.apply(context.Background(), fmt.Sprintf("00000000-0000-4000-8000-%012d", n+1000), request)
		if err != nil || !offered(out) || out.Outcome.Phase != "completed" || out.Outcome.Publication != "durable" {
			t.Fatalf("fresh real mutation receipt unavailable: %+v %v", out, err)
		}
		data, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil || string(data) != "after" {
			t.Fatal("new file edit did not execute exactly once", err)
		}
		if err := owner.acknowledge(context.Background(), out.ReceiptID, out.Pending); err != nil {
			t.Fatal("current delivery ACK unconfirmed", err)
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

// documentNext is one host wait for a settings state later than any.
func documentNext(ctx context.Context, r *container, wait time.Duration) (*envelope.Outcome, error) {
	body := json.RawMessage(fmt.Sprintf(`{"after":"18446744073709551615","deadlineMillis":"%d"}`, time.Now().Add(wait).UnixMilli()))
	methods, err := invocation.Open(bind.Settings(r.computer().settings, r.computer().settingsClaim))
	if err != nil {
		return nil, err
	}
	return methods["computer.settings.document.next"].Handle(ctx, envelope.Request{Body: body})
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
	// The connector offers a member mutation and process methods from these two.
	if r.chat().retirement != nil || r.computer().mutations != nil || r.computer().ingress.processes != nil {
		t.Fatal("fresh run without settings mutations gained mutation or process authority")
	}
	original := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	if err = os.Rename(original, original+".retained"); err != nil {
		t.Fatal(err)
	}
	if err = r.fresh.Verify(); err == nil {
		t.Fatal("lost current claim accepted")
	}
	methods, _ := r.Methods()
	out, err := methods["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "close-lost", Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" {
		t.Fatal(out, err)
	}
	// The method guard and the drain each verify the claim on their own.
	status, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	if err != nil || status.Status != "unknown" || status.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("lost claim still served", status, err)
	}
	drain, err := freshSessionMethods(t, r)["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "drain-lost", Body: []byte(`{}`)})
	if err != nil || drain.Status != "unknown" || drain.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("lost claim drained", drain, err)
	}
	if err = r.Close(); err == nil {
		t.Fatal("lost claim close reported clean")
	}
}

// claimDroppingStore loses the session claim while the drain reads Settings.
type claimDroppingStore struct {
	*deliveryStoreFixture
	drop func()
}

func (s claimDroppingStore) Load(ctx context.Context) (deliverydomain.Snapshot, error) {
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
	withDeliveryStore(t, r, claimDroppingStore{&deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 2}}}, func() {
		if !dropped {
			dropped = true
			if err := os.Rename(claim, claim+".retained"); err != nil {
				t.Error(err)
			}
		}
	}})
	// The drain itself, without the method guard that verifies the claim too.
	out, err := freshSessionMethods(t, r)["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "drain-dropped", Body: []byte(`{}`)})
	if err != nil || !dropped || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("dropped claim reported drained", dropped, out, err)
	}
	if !r.chat().browser.State().Quiesced {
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
	methods, err := r.Methods()
	if err != nil {
		t.Fatal(err)
	}
	status := func() *envelope.Outcome {
		t.Helper()
		out, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := status(); out.Status != "ok" {
		t.Fatal("open session refused its status", out)
	}
	// The connector's session admission holds Close at the connector's shutdown,
	// which comes before the claim is released.
	release, err := session.FixtureOf(r.computer().connector.Service).Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(release)
	defer release()
	closed := make(chan error, 1)
	go func() { closed <- r.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for status().Status == "ok" {
		if time.Now().After(deadline) {
			t.Fatal("close did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err := r.fresh.Verify(); err != nil {
		t.Fatal("claim released before the connector shut down", err)
	}
	if out := status(); out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("closing session still served", out)
	}
	release()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}
