//go:build darwin || linux

package container

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	archivepolicy "github.com/legrch/farol/modules/chat/app/capabilities/archive"
	chatcapability "github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	"github.com/legrch/farol/pkg/profile"
)

// Native stores and canonical consumed history; process closure, terminal and
// Settings remain explicit fixture facts. This never opens a real Dev profile.
// Only a built-core host lane retains its fixture as evidence; in-process tests
// remove it when they pass.
func preservedEmptyProfileFixture(t *testing.T, retain bool) preservedProfileInspectionInput {
	t.Helper()
	return preservedEmptyHistoryProfileFixture(t, 3, false, retain)
}

// Keep consumed-but-unretired history distinct from the daily profile's empty,
// already retired current incarnation with an acknowledged normal terminal.
func preservedEmptyHistoryProfileFixture(t *testing.T, incarnations int, retired, retain bool) preservedProfileInspectionInput {
	t.Helper()
	launch, runtime := retirementStorageFixtureOwnerAt(t, true, true, "owner-desktop", retain, "Farol Dev")
	generation := "generation-1"
	for cycle := 1; cycle <= incarnations; cycle++ {
		if cycle == incarnations && !retired {
			break
		}
		response := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: fmt.Sprintf("empty-history-%d", cycle)})
		var publication wire.CoreRetirementPrepared
		if response.Status != "ok" || json.Unmarshal(response.Data, &publication) != nil {
			t.Fatal("empty history publication failed")
		}
		response = retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
		var ack wire.CoreRetirementAcknowledged
		if response.Status != "ok" || json.Unmarshal(response.Data, &ack) != nil {
			t.Fatal("empty history ACK failed")
		}
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
		terminal := wire.CoreTerminalObservation{HandoffId: ack.HandoffId, ReceiptDigest: ack.ReceiptDigest, AckDigest: ack.AckDigest, BackendGeneration: generation, HostLifetimeId: launch.HostLifetimeID, ChildLaunchId: launch.ChildLaunchID, ExitCode: "0"}
		if err := recordNativeTerminal(context.Background(), launch.Profile, terminal, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if cycle == incarnations {
			break
		}
		generation = fmt.Sprintf("empty-generation-%d", cycle+1)
		launch.StoreMode, launch.PreviousHostDrainConfirmed = "open", true
		launch.HostLifetimeID, launch.ChildLaunchID = fmt.Sprintf("empty-host-%d", cycle+1), fmt.Sprintf("empty-child-%d", cycle+1)
		var err error
		runtime, err = NewNativeRuntime(context.Background(), launch, generation, BuildID)
		if err != nil {
			t.Fatal(err)
		}
		withDeliveryStore(t, runtime, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}})
	}
	// Unretired fixtures close without inventing retirement or terminal. Retired
	// fixtures have already closed and recorded their original terminal above.
	if !retired {
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	defer qualified.Close()
	computer, chat, err := qualified.Roots()
	if err != nil {
		t.Fatal(err)
	}
	access, err := os.ReadFile(filepath.Join(computer.Path, "computer-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	return preservedProfileInspectionInput{Profile: recovery.RecoveryProfile(launch.Profile), OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, AccessDigest: sha256.Sum256(access), Selection: store.PreservedRecoverySelection{
		OperationID: freshEmptyRecoveryFixtureUUID(t),
		Current:     store.PreservedRecoveryBinding{Scope: journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation}, ParentRoot: journal.Root{Device: launch.Profile.Device, Inode: launch.Profile.Inode, OwnerUID: chat.OwnerUID}, ChatRoot: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
		Next:        journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: "fresh-empty-maintenance"}, BuildID: BuildID, HostLifetimeID: "fresh-empty-host", ChildLaunchID: "fresh-empty-child",
	}}
}

// The daily shape is not the consumed-but-unretired test-profile shape. An
// existing retirement and normal terminal select metadata only; the enclosing
// host must still qualify its new maintenance and retain historical UNKNOWN.
func TestPreservedProfileDiscoveryNativeRetiredEmptyDailyHistory(t *testing.T) {
	in := preservedEmptyHistoryProfileFixture(t, 33, true, false)
	before := snapshotPreservedObservationTree(t, in.Profile.Root)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	calls := 0
	err := discoverPreservedProfile(ctx, preservedProfileDiscoveryRequest(in), func(v preservedProfileInspection) error {
		calls++
		base := store.PreservedRecoveryObservation{Scope: v.Lifecycle.Scope, ParentRoot: v.Handoff.ParentRoot, ChatRoot: v.Handoff.ChatRoot, ResultsRoot: v.Results.Root, ResultsStorageRoot: v.Results.StorageRoot, HandoffDigest: v.Handoff.HeadDigest, LifecycleDigest: v.Lifecycle.SnapshotDigest, ResultsDigest: v.Results.SnapshotDigest, HandoffSteps: v.Handoff.Steps, Incarnations: v.Lifecycle.Incarnations, RetirementPresent: true}
		if len(base.Incarnations) != 33 || v.Lifecycle.Retirement == nil || v.Handoff.HeadStage != handoff.Terminated {
			t.Fatal("daily fixture lost original retired history")
		}
		if plan, err := (archivepolicy.Policy{}).Select(v.Plan.Selection, base); plan != nil || err == nil {
			t.Fatal("ordinary nonempty policy started accepting empty observations")
		}
		for _, fault := range []string{"missing-head", "not-empty-chain", "missing-ack", "missing-terminal", "bad-exit", "ack-digest", "head-digest", "missing-retirement", "retirement-revision", "retirement-turns", "retirement-absent", "root", "results-root", "lifecycle-digest", "scope", "reuse-generation", "reuse-host", "reuse-child", "writes", "unknown"} {
			t.Run(fault, func(t *testing.T) {
				s, o := v.Plan.Selection, base
				h := *v.Handoff.EmptyHead
				r := handoff.CopyRecord(*h.Record)
				h.Record = &r
				head := &h
				retired := &chatcapability.RecordedEmptyRetirement{PreviousRevision: v.Lifecycle.Retirement.PreviousRevision, Revision: v.Lifecycle.Retirement.Revision, TurnCount: v.Lifecycle.Retirement.TurnCount}
				switch fault {
				case "missing-head":
					head = nil
				case "not-empty-chain":
					h.EmptyRetirementChain = false
				case "missing-ack":
					r.ACK = nil
				case "missing-terminal":
					r.Terminal = nil
				case "bad-exit":
					n := 1
					r.Terminal.ExitCode = &n
				case "ack-digest":
					r.Terminal.KnownACKDigest = [32]byte{}
				case "head-digest":
					h.Digest[0] ^= 1
				case "missing-retirement":
					retired = nil
				case "retirement-revision":
					retired.Revision++
				case "retirement-turns":
					retired.TurnCount = 1
				case "retirement-absent":
					o.RetirementPresent = false
				case "root":
					s.Current.ChatRoot.Inode++
				case "results-root":
					o.ResultsStorageRoot = o.ChatRoot
				case "lifecycle-digest":
					s.LifecycleDigest[0] ^= 1
				case "scope":
					s.Current.Scope.BackendGeneration = "wrong"
				case "reuse-generation":
					s.Next.BackendGeneration = o.Incarnations[0]
				case "reuse-host":
					s.HostLifetimeID = r.Publication.Binding.HostLifetimeID
				case "reuse-child":
					s.ChildLaunchID = r.Publication.Binding.ChildLaunchID
				case "writes":
					o.WriteCount = 1
				case "unknown":
					o.ResultsUnresolved = true
				}
				if p, err := (archivepolicy.Policy{}).SelectRetiredEmpty(s, o, head, retired, emptyRecoveryRecordValidator{}); p != nil || err == nil {
					t.Fatal("invalid retired selection admitted", fault, err)
				}
			})
		}
		return nil
	})
	unchangedPreservedObservationTree(t, in.Profile.Root, before)
	if err != nil || calls != 1 {
		t.Fatal("canonical retired daily metadata was not selected", err, calls)
	}
}

func TestPreservedProfileDiscoveryNativeConsumedEmptyHistory(t *testing.T) {
	in := preservedEmptyProfileFixture(t, false)
	before := snapshotPreservedObservationTree(t, in.Profile.Root)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	calls := 0
	err := discoverPreservedProfile(ctx, preservedProfileDiscoveryRequest(in), func(v preservedProfileInspection) error {
		calls++
		if v.Lifecycle.WriteCount != 0 || v.Lifecycle.TurnCount != 0 || v.Results.ResultCount != 0 || len(v.Lifecycle.Incarnations) != 3 || v.Lifecycle.Retirement != nil {
			t.Fatal("fixture did not retain consumed empty history")
		}
		return nil
	})
	unchangedPreservedObservationTree(t, in.Profile.Root, before)
	if err != nil || calls != 1 {
		t.Fatal("canonical consumed empty history was not routed", err, calls)
	}
}

func TestPreservedProfileNativeEmptySelectionKeepsExistingRefusals(t *testing.T) {
	in := preservedEmptyProfileFixture(t, false)
	before := snapshotPreservedObservationTree(t, in.Profile.Root)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := discoverPreservedProfile(ctx, preservedProfileDiscoveryRequest(in), func(v preservedProfileInspection) error {
		base := store.PreservedRecoveryObservation{Scope: v.Lifecycle.Scope, ParentRoot: v.Handoff.ParentRoot, ChatRoot: v.Handoff.ChatRoot, ResultsRoot: v.Results.Root, ResultsStorageRoot: v.Results.StorageRoot, HandoffDigest: v.Handoff.HeadDigest, LifecycleDigest: v.Lifecycle.SnapshotDigest, ResultsDigest: v.Results.SnapshotDigest, HandoffSteps: v.Handoff.Steps, Incarnations: v.Lifecycle.Incarnations}
		unknown := base
		unknown.ResultsUnresolved = true
		if plan, err := selectPreservedProfilePlan(v.Plan.Selection, unknown, v.Handoff.EmptyHead, nil); err != nil || plan == nil || !plan.RetainsUnresolvedResults {
			t.Fatal("unresolved results were routed as empty or lost", err)
		}
		for _, fault := range []string{"missing-head", "not-empty-chain", "retirement", "results-digest", "handoff-digest", "lifecycle-digest", "chat-root", "parent-root", "scope", "reuse-generation", "reuse-host", "reuse-child", "invalid-operation", "invalid-build", "steps"} {
			t.Run(fault, func(t *testing.T) {
				s, o, head := v.Plan.Selection, base, *v.Handoff.EmptyHead
				h := &head
				switch fault {
				case "missing-head":
					h = nil
				case "not-empty-chain":
					head.EmptyRetirementChain = false
				case "retirement":
					o.RetirementPresent = true
				case "results-digest":
					s.ResultsDigest[0] ^= 1
				case "handoff-digest":
					s.HandoffDigest[0] ^= 1
				case "lifecycle-digest":
					s.LifecycleDigest[0] ^= 1
				case "chat-root":
					s.Current.ChatRoot.Inode++
				case "parent-root":
					s.Current.ParentRoot.Inode++
				case "scope":
					s.Current.Scope.BackendGeneration = "another-scope"
				case "reuse-generation":
					s.Next.BackendGeneration = o.Incarnations[0]
				case "reuse-host":
					s.HostLifetimeID = head.Record.Consumption.NextBinding.HostLifetimeID
				case "reuse-child":
					s.ChildLaunchID = head.Record.Consumption.NextBinding.ChildLaunchID
				case "invalid-operation":
					s.OperationID = "invalid"
				case "invalid-build":
					s.BuildID = ""
				case "steps":
					o.HandoffSteps = 0
				}
				if plan, err := selectPreservedProfilePlan(s, o, h, nil); err == nil || plan != nil {
					t.Fatal("invalid empty selection gained archive metadata", fault)
				}
			})
		}
		return nil
	})
	unchangedPreservedObservationTree(t, in.Profile.Root, before)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPreservedProfileNativeEmptyPreparationRetainsHistoryAndFence(t *testing.T) {
	testPreservedEmptyPreparation(t, false)
}

func TestPreservedProfileNativeRetiredEmptyPreparationRetainsHistoryAndFence(t *testing.T) {
	testPreservedEmptyPreparation(t, true)
}

func testPreservedEmptyPreparation(t *testing.T, retired bool) {
	t.Helper()
	for _, lostACK := range []bool{false, true} {
		t.Run(map[bool]string{false: "acknowledged", true: "lost-ack"}[lostACK], func(t *testing.T) {
			var in preservedProfileInspectionInput
			if retired {
				in = preservedEmptyHistoryProfileFixture(t, 33, true, false)
			} else {
				in = preservedEmptyProfileFixture(t, false)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var oldChat profile.Root
			var original map[string]emptyRecoveryFile
			if err := discoverPreservedProfile(ctx, preservedProfileDiscoveryRequest(in), func(v preservedProfileInspection) error {
				in.Selection = v.Plan.Selection
				oldChat = profile.Root(v.Chat)
				var err error
				original, err = emptyRecoveryArchiveFiles(ctx, profile.Root(v.Chat))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			computer := snapshotPreservedObservationTree(t, filepath.Join(in.Profile.Root, "computer"))
			calls := 0
			ack, err := preparePreservedProfileRecovery(ctx, in, func(p handoff.Publication) error {
				calls++
				if p.Binding.BackendGeneration != in.Selection.Next.BackendGeneration || p.Binding.ChatRoot == in.Selection.Current.ChatRoot || p.Binding.HostLifetimeID != in.Selection.HostLifetimeID {
					t.Fatal("old lifetime reused")
				}
				if lostACK {
					return errors.New("fixture host ACK unavailable")
				}
				return nil // Fixture ACK, never live host or process proof.
			})
			if calls != 1 || (!lostACK && (err != nil || ack.HandoffId == "")) || (lostACK && (err == nil || ack.HandoffId != "")) {
				t.Fatal("incorrect fresh ACK outcome", err, calls)
			}
			archived := oldChat
			archived.Path = filepath.Join(in.Profile.Root, "chat-retired-"+in.Selection.OperationID)
			current, err := emptyRecoveryArchiveFiles(ctx, archived)
			if err != nil || !reflect.DeepEqual(original, current) {
				t.Fatal("original consumed history changed", err)
			}
			unchangedPreservedObservationTree(t, filepath.Join(in.Profile.Root, "computer"), computer)
			if _, err := os.Lstat(emptyRecoveryPendingPath(in.Profile.Root)); err != nil {
				t.Fatal("pending fence lost before terminal", err)
			}
			before := recoverySnapshot(t, in.Profile.Root)
			if _, err := preparePreservedProfileRecovery(ctx, in, func(handoff.Publication) error { t.Fatal("old operation repeated"); return nil }); err == nil {
				t.Fatal("preparation replayed")
			}
			if !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
				t.Fatal("rejected replay changed custody")
			}
		})
	}
}
