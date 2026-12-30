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
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"golang.org/x/sys/unix"
)

// Actual normal NativeRuntime, native private journal and native exact-hash edit.
// The settings document, workspace consent and host terminal/drain facts are
// explicit fixtures. Real host storage/pipe are qualified separately. This is not
// an Electron/package/installed or real host retirement observation.
func nativeSettingsCall(t *testing.T, runtime *container, method, operation string, body any) *envelope.Outcome {
	t.Helper()
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	selected, exists := methods[method]
	if !exists {
		t.Fatalf("method absent: %s", method)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := selected.Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw})
	if err != nil || out == nil {
		t.Fatalf("%s: %v %#v", method, err, out)
	}
	return out
}
func nativeSettingsPublication(t *testing.T, runtime *container, workspace string, generation int) wire.ComputerAuthorityPublication {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Lstat(workspace, &stat); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprint(generation)
	fence, err := runtime.computer().ingress.Deactivate(context.Background(), "deactivate-"+prefix)
	if err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{OwnerID: "owner", ComputerID: runtime.computer().ingress.computerID, Generation: uint64(generation),
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "00000000-0000-4000-8000-000000000004", Root: workspace, Access: authority.WriteAccess,
			RootIdentity: authority.RootIdentity{Device: fmt.Sprint(stat.Dev), Inode: fmt.Sprint(stat.Ino)}}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: time.UnixMilli(time.Now().Add(time.Hour).UnixMilli()).UTC()}
	publication, err := runtime.computer().ingress.Publish(context.Background(), "publish-"+prefix, publishing{withdrawn: *fence, SettingsRevision: prefix, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	return *publication
}
func TestNativeSettingsMutationNormalRuntimeAndCleanRejoin(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(workspace, "note.md")
	const original = "one old fragment\n"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	before, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(original))
	request := wire.ComputerSettingsEditRequest{Publication: publication, WorkspaceId: "00000000-0000-4000-8000-000000000004", RelativePath: "note.md", ExpectedSHA256: hex.EncodeToString(hash[:]), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
	store := &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
	withDeliveryStore(t, runtime, store)
	out, err := deliveryRoot{owner: runtime.computer().settingsDelivery}.apply(context.Background(), deliveryOperation, request)
	if err != nil || !offered(out) {
		t.Fatalf("edit: %+v %v", out, err)
	}
	completed := out.Outcome
	if completed.Phase != "completed" || completed.Publication != "durable" || completed.Receipt == nil {
		t.Fatalf("edit result: %+v", completed)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != "one new fragment\n" {
		t.Fatal("native edit did not publish exact text", err)
	}
	mutatedHash := sha256.Sum256(after)
	if completed.Receipt.AfterSHA256 != hex.EncodeToString(mutatedHash[:]) || completed.Receipt.BeforeSHA256 == nil || *completed.Receipt.BeforeSHA256 != request.ExpectedSHA256 {
		t.Fatal("receipt not actual bytes")
	}
	afterChat, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil || string(before) != string(afterChat) || runtime.computer().ingress.consumed() != 0 {
		t.Fatal("Settings created synthetic Chat/Task authority")
	}
	// Exact mutation root survived actual retirement and a distinct backend owner.
	terminal := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, terminal, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.HostLifetimeID, launch.ChildLaunchID = "host-2", "child-2"
	launch.PreviousHostDrainConfirmed = true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	})
	// Restore the actual saved pending fixture into the distinct delivery owner.
	withDeliveryStore(t, next, store)
	restored := deliveryRoot{owner: next.computer().settingsDelivery}
	redelivered, err := restored.observe(context.Background(), out.Pending)
	if err != nil || !offered(redelivered) || redelivered.Outcome.Phase != "completed" || redelivered.Outcome.ComputerGeneration != 1 {
		t.Fatalf("retained result: %+v %v", redelivered, err)
	}
	crossed := out.Pending
	crossed.RelativePath = "other.md"
	if _, err := restored.observe(context.Background(), crossed); err == nil {
		t.Fatal("crossed path rejoined")
	}
	if err := restored.acknowledge(context.Background(), redelivered.ReceiptID, redelivered.Pending); err != nil {
		t.Fatal("ACK failed", err)
	}
	request.Publication = nativeSettingsPublication(t, next, workspace, 2)
	store.value.Current.Generation = 2
	if _, err := restored.apply(context.Background(), deliveryOperation, request); err == nil {
		t.Fatal("original operation readmitted")
	}
	conflict := request
	conflict.ExpectedSHA256 = strings.Repeat("0", 64)
	failed, err := restored.apply(context.Background(), "00000000-0000-4000-8000-000000000005", conflict)
	if err != nil || failed.Outcome == nil || failed.Outcome.Phase != "failed" || failed.Outcome.Publication != "durable" {
		t.Fatalf("hash conflict not retained: %+v %v", failed, err)
	}
	unchanged, err := os.ReadFile(target)
	if err != nil || string(unchanged) != string(after) {
		t.Fatal("replay mutated target", err)
	}
	records, err := os.ReadDir(filepath.Join(launch.Profile.Root, "computer", "mutations"))
	if err != nil || len(records) != 2 {
		t.Fatal("unexpected mutation publications", err, len(records))
	}
}
func TestNativeSettingsMutationUnknownBlocksRetirement(t *testing.T) {
	for _, stage := range []string{"pending", "unknown", "memory_only"} {
		t.Run(stage, func(t *testing.T) {
			_, runtime := retirementStorageFixture(t, true)
			viewMutations(runtime.computer().mutations).fixture().Put("uncertain", &settingsMutationOperation{Pending: stage == "pending", Settled: false})
			out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-uncertain"})
			ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "handoff-uncertain", ReceiptDigest: strings.Repeat("a", 64)})
			if out.Status != "unknown" || ack.Status != "refused" {
				t.Fatal("uncertain mutation licensed successor", out, ack)
			}
			head, err := runtime.chat().handoffRepo.Load(context.Background())
			if err != nil || head.Record != nil {
				t.Fatal("retirement publication preceded mutation gate", err)
			}
		})
	}
}
