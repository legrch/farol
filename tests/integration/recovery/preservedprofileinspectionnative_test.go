//go:build darwin || linux

package recovery_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
	"golang.org/x/sys/unix"
)

var preservedProfileNative = flag.Bool("preserved-profile-native", false, "run native whole-profile preservation fixtures")

// A closed profile with two finished chat turns and, unless withFile is false,
// one confirmed edit of a file. The core made all of it through its desktop
// methods; the picker's answer and the provider page are explicit doubles. No
// Electron, child exit, original host/descendant closure or installed
// maintenance is proved.
func preservedProfileFixture(t *testing.T, unresolved bool, withFile ...bool) (preservedProfileInspectionInput, string) {
	t.Helper()
	if !*preservedProfileNative {
		t.Skip("requires -preserved-profile-native")
	}
	base := role.Directory(t)
	launch := profileBelow(t, base, "owner-desktop", "Farol Dev")
	launch.Home, launch.HostLifetimeID, launch.ChildLaunchID = base, "original-fixture-host", "original-fixture-child"
	launch.StateDirectory = filepath.Join(base, "state")
	if err := os.Mkdir(launch.StateDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	workspace, target := workspaceBelow(t, base, "one old fragment\n")
	runtime := role.Start(t, launch, "original-generation")
	doFile := len(withFile) == 0 || withFile[0]
	approved, operationID := approve(t, runtime, workspace), ""
	if doFile {
		operationID = edit(t, runtime, approved, target, "old", "new")
		raw, err := os.ReadFile(target)
		if err != nil || string(raw) != "one new fragment\n" {
			t.Fatal("actual File bytes missing", err)
		}
	}
	provider := &page{t: t, runtime: runtime}
	first := provider.turn("operation-1", nil)
	provider.turn("operation-2", &first)
	if provider.sends != 2 {
		t.Fatal("unexpected browser fixture Send count")
	}
	// Deliberately no old Retire, initiating ACK or terminal recorder.
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	if unresolved {
		if err := os.WriteFile(filepath.Join(launch.Profile.Root, "chat", "chat-results", "chat-results.unknown"), []byte("UNKNOWN"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q, err := profile.Qualify(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	computer, chat, err := q.Roots()
	if err != nil {
		t.Fatal(err)
	}
	scope := journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: "original-generation"}
	h, err := handoffrepo.AcquirePreservationInspection(bounded, handoffRoots(launch, chat), scope)
	if err != nil {
		t.Fatal(err)
	}
	hv, err := h.Observation()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	l, err := lifecyclerepo.AcquirePreservationInspection(bounded, lifecyclerepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}, scope, lifecyclerepo.Limits{Bytes: 1048576, Records: 4096})
	if err != nil {
		t.Fatal(err)
	}
	lv, err := l.Observation()
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := result.AcquirePreservationInspection(bounded, result.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: lv.Root}, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	rv, err := r.Observation()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	access, err := os.ReadFile(filepath.Join(computer.Path, "computer-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected []mutationrepo.ExpectedOwnerRecord
	if doFile {
		names, err := os.ReadDir(filepath.Join(computer.Path, "mutations"))
		if err != nil || len(names) != 1 {
			t.Fatal("fixture expected exactly its one native File journal", err)
		}
		key := names[0].Name()
		record, err := os.ReadFile(filepath.Join(computer.Path, "mutations", key))
		if err != nil {
			t.Fatal(err)
		}
		var stored struct {
			SchemaVersion int
			Kind          string
			Record        struct {
				Identity                                 domain.Identity
				ComputerGeneration                       uint64
				WorkspaceID, RelativePath, RequestDigest string
				Phase                                    string
			}
		}
		if json.Unmarshal(record, &stored) != nil || stored.SchemaVersion != 2 || stored.Kind != "workspace_owner_mutation" || stored.Record.Phase != "completed" || stored.Record.Identity.OperationID != operationID {
			t.Fatal("unexpected native File record")
		}
		binding := domain.Binding{Identity: stored.Record.Identity, ComputerGeneration: stored.Record.ComputerGeneration, WorkspaceID: stored.Record.WorkspaceID, RelativePath: stored.Record.RelativePath, RequestDigest: stored.Record.RequestDigest}
		digest := sha256.Sum256(record)
		expected = []mutationrepo.ExpectedOwnerRecord{{Key: key, SHA256: hex.EncodeToString(digest[:]), Binding: binding}}
	}
	in := preservedProfileInspectionInput{Profile: recovery.RecoveryProfile(launch.Profile), OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, AccessDigest: sha256.Sum256(access), Mutations: seamConvert[[]recovery.ComputerOwnerRecord](t, expected), Selection: store.PreservedRecoverySelection{OperationID: freshID(t), Current: store.PreservedRecoveryBinding{Scope: scope, ParentRoot: hv.ParentRoot, ChatRoot: hv.ChatRoot}, Next: journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: "fresh-maintenance-generation"}, BuildID: boot.BuildID, HostLifetimeID: "new-maintenance-host", ChildLaunchID: "new-maintenance-child", HandoffDigest: hv.HeadDigest, LifecycleDigest: lv.SnapshotDigest, ResultsDigest: rv.SnapshotDigest}}
	return in, workspace
}

func TestPreservedProfileNativeCompositeRetainsClaimsAndBytes(t *testing.T) {
	in, workspace := preservedProfileFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := recoverySnapshot(t, in.Profile.Root)
	fileBefore, err := os.ReadFile(filepath.Join(workspace, "note.md"))
	if err != nil {
		t.Fatal(err)
	}
	visits := 0
	err = inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
		visits++
		if v.Lifecycle.TurnCount != 2 || v.Results.ResultCount != 2 || !v.Results.Unresolved || v.Mutations == nil || len(v.Mutations.Retained) != 1 || !v.Plan.RetainsUnresolvedResults {
			t.Fatal("lost actual nonempty/UNKNOWN metadata")
		}
		paths := []string{"computer/computer-access.lock", "chat/chat-handoff.claim", "chat/chat-lifecycle.claim", "chat/chat-results/chat-results.claim", "computer/.mutation-writer.lock"}
		for _, name := range paths {
			fd, err := unix.Open(filepath.Join(in.Profile.Root, name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			lockErr := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
			closeErr := unix.Close(fd)
			if lockErr != unix.EWOULDBLOCK || closeErr != nil {
				t.Fatal("composite released an original claim", name, lockErr, closeErr)
			}
		}
		return nil
	})
	if err != nil || visits != 1 {
		t.Fatal("native composite refused", err, visits)
	}
	after := recoverySnapshot(t, in.Profile.Root)
	fileAfter, err := os.ReadFile(filepath.Join(workspace, "note.md"))
	if err != nil || !reflect.DeepEqual(before, after) || string(fileBefore) != string(fileAfter) {
		t.Fatal("read-only composite changed original state", err)
	}
}

func TestPreservedProfileNativeRefusesFinalChangeAndCancellation(t *testing.T) {
	for _, fault := range []string{"profile-staging", "metadata-added", "task-staging", "chat-staging", "mutation-staging", "cancel", "lagging-expiry", "visitor-error"} {
		t.Run(fault, func(t *testing.T) {
			in, _ := preservedProfileFixture(t, false)
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			deadline := time.Now().Add(10 * time.Second)
			if fault == "lagging-expiry" {
				deadline = time.Now().Add(300 * time.Millisecond)
			}
			lag := &preservedProfileLagContext{Context: parent, until: deadline}
			sentinel := errors.New("trusted visitor refused")
			visits := 0
			var before map[string]string
			err := inspectPreservedProfile(lag, in, func(preservedProfileInspection) error {
				visits++
				switch fault {
				case "profile-staging":
					if err := os.WriteFile(filepath.Join(in.Profile.Root, ".unknown"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				case "metadata-added":
					if err := os.WriteFile(filepath.Join(in.Profile.Root, "profile.json"), []byte("{}"), 0600); err != nil {
						t.Fatal(err)
					}
				case "task-staging":
					if err := os.WriteFile(filepath.Join(in.Profile.Root, "task", ".unknown"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				case "chat-staging":
					if err := os.WriteFile(filepath.Join(in.Profile.Root, "chat", ".unknown"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				case "mutation-staging":
					if err := os.WriteFile(filepath.Join(in.Profile.Root, "computer", "mutations", ".unknown"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					cancel()
				case "lagging-expiry":
					time.Sleep(time.Until(deadline) + time.Millisecond)
				}
				before = recoverySnapshot(t, in.Profile.Root)
				return sentinel
			})
			if err == nil || visits != 1 || !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
				t.Fatal("final refusal or custody lost", err, visits)
			}
			// The common access boundary classifies callback errors; no original error
			// string is promoted into settlement or a successful partial observation.
			if lag.reads != 1 {
				t.Fatal("original deadline reread", lag.reads)
			}
		})
	}
}

func TestPreservedProfileNativePreparationArchivesUnknownWithoutOldRetirement(t *testing.T) {
	in, _ := preservedProfileFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var original map[string]emptyRecoveryFile
	var oldChat profile.Root
	if err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
		oldChat = profile.Root(v.Chat)
		var err error
		original, err = emptyRecoveryArchiveFiles(ctx, profile.Root(v.Chat))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	ack, err := preparePreservedProfileRecovery(ctx, in, func(p handoff.Publication) error {
		calls++
		if p.Binding.BackendGeneration != in.Selection.Next.BackendGeneration || p.Binding.ChatRoot == in.Selection.Current.ChatRoot || p.Binding.HostLifetimeID != in.Selection.HostLifetimeID {
			t.Fatal("new maintenance attributed to original lifetime")
		}
		return nil // Explicit host-ACK fixture; not a native child/host proof.
	})
	if err != nil || calls != 1 || ack.HandoffId == "" {
		t.Fatal("native archive preparation refused", err, calls)
	}
	archived := oldChat
	archived.Path = filepath.Join(in.Profile.Root, "chat-retired-"+in.Selection.OperationID)
	current, err := emptyRecoveryArchiveFiles(ctx, archived)
	if err != nil || !reflect.DeepEqual(original, current) {
		t.Fatal("original nonempty/UNKNOWN archive changed", err)
	}
	if _, err := os.Lstat(emptyRecoveryPendingPath(in.Profile.Root)); err != nil {
		t.Fatal("pending fence removed before real terminal", err)
	}
	before := recoverySnapshot(t, in.Profile.Root)
	if _, err := preparePreservedProfileRecovery(ctx, in, func(handoff.Publication) error { t.Fatal("second maintenance initiated"); return nil }); err == nil {
		t.Fatal("original maintenance replayed")
	}
	if !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
		t.Fatal("refused second call changed new state")
	}
}

func TestPreservedProfileNativeEmptyMutationBranchKeepsChat(t *testing.T) {
	in, workspace := preservedProfileFixture(t, false, false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := recoverySnapshot(t, in.Profile.Root)
	visits := 0
	err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
		visits++
		if v.EmptyMutations == nil || v.Mutations != nil || v.Results.ResultCount != 2 || v.Lifecycle.TurnCount != 2 {
			t.Fatal("empty Computer discarded nonempty Chat")
		}
		return nil
	})
	raw, readErr := os.ReadFile(filepath.Join(workspace, "note.md"))
	if err != nil || readErr != nil || visits != 1 || string(raw) != "one old fragment\n" || !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
		t.Fatal("empty mutation branch changed existing state", err, readErr, visits)
	}
}

func TestPreservedProfileNativeUnconfirmedInitiatingACKKeepsFence(t *testing.T) {
	for _, fault := range []string{"ack-lost", "lagging-expiry"} {
		t.Run(fault, func(t *testing.T) {
			in, workspace := preservedProfileFixture(t, true)
			parent := &preservedProfileLagContext{Context: context.Background(), until: time.Now().Add(10 * time.Second)}
			if fault == "lagging-expiry" {
				parent.until = time.Now().Add(time.Second)
			}
			fileBefore, err := os.ReadFile(filepath.Join(workspace, "note.md"))
			if err != nil {
				t.Fatal(err)
			}
			var chat profile.Root
			var original map[string]emptyRecoveryFile
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
				chat = profile.Root(v.Chat)
				var err error
				original, err = emptyRecoveryArchiveFiles(ctx, profile.Root(v.Chat))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			ack, err := preparePreservedProfileRecovery(parent, in, func(handoff.Publication) error {
				calls++
				if fault == "ack-lost" {
					return errors.New("initiating ACK unavailable")
				}
				time.Sleep(time.Until(parent.until) + time.Millisecond)
				return nil
			})
			if err == nil || calls != 1 || ack.HandoffId != "" {
				t.Fatal("unconfirmed ACK became success", err, calls, ack)
			}
			if parent.reads != 1 || parent.Err() != nil {
				t.Fatal("did not exercise the fixed original deadline", parent.reads, parent.Err())
			}
			chat.Path = filepath.Join(in.Profile.Root, "chat-retired-"+in.Selection.OperationID)
			archived, err := emptyRecoveryArchiveFiles(ctx, chat)
			if err != nil || !reflect.DeepEqual(original, archived) {
				t.Fatal("failed preparation lost original archive", err)
			}
			if _, err := os.Lstat(emptyRecoveryPendingPath(in.Profile.Root)); err != nil {
				t.Fatal("lost permanent intent", err)
			}
			before := recoverySnapshot(t, in.Profile.Root)
			unexpected, err := role.Open(context.Background(), role.Launch{Profile: profile.Binding(in.Profile), OwnerID: in.OwnerID, ComputerID: in.ComputerID, Home: filepath.Dir(workspace), StoreMode: "open", HostLifetimeID: "withheld-host", ChildLaunchID: "withheld-child", PreviousHostDrainConfirmed: true, SettingsMutations: true}, "withheld-generation")
			if unexpected != nil {
				if closeErr := unexpected.Close(); closeErr != nil {
					t.Error(closeErr)
				}
				t.Fatal("pending unknown maintenance returned a normal writer")
			}
			if err == nil {
				t.Fatal("pending unknown maintenance admitted a normal writer")
			}
			raw, err := os.ReadFile(filepath.Join(workspace, "note.md"))
			if err != nil || string(raw) != string(fileBefore) || !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
				t.Fatal("refused writer changed existing state", err)
			}
		})
	}
}

func TestPreservedProfileNativePriorArchiveAndMetadataStayExact(t *testing.T) {
	in, _ := preservedProfileFixture(t, true)
	prior := filepath.Join(in.Profile.Root, "chat-retired-"+freshID(t))
	if err := os.Mkdir(prior, 0700); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(prior, "retained.unknown")
	if err := os.WriteFile(held, []byte("UNKNOWN"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(in.Profile.Root, "profile.json")
	if err := os.WriteFile(metadata, []byte("{\"fixture\":\"opaque-metadata-custody\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	priorStat := unix.Stat_t{}
	metaStat := unix.Stat_t{}
	if unix.Lstat(prior, &priorStat) != nil || unix.Lstat(metadata, &metaStat) != nil {
		t.Fatal("prior custody observation failed")
	}
	ack, err := preparePreservedProfileRecovery(ctx, in, func(handoff.Publication) error { return nil })
	if err != nil || ack.HandoffId == "" {
		t.Fatal("prior immutable archive blocked qualified new preservation", err)
	}
	var afterPrior, afterMeta unix.Stat_t
	if unix.Lstat(prior, &afterPrior) != nil || unix.Lstat(metadata, &afterMeta) != nil || !sameEmptyRecoveryStat(priorStat, afterPrior) || !sameEmptyRecoveryStat(metaStat, afterMeta) {
		t.Fatal("prior archive or metadata version changed")
	}
	raw, err := os.ReadFile(held)
	if err != nil || string(raw) != "UNKNOWN" {
		t.Fatal("prior unknown was lost", err)
	}
}

func TestPreservedProfileNativeRefusesChangedPriorArchive(t *testing.T) {
	in, _ := preservedProfileFixture(t, false)
	prior := filepath.Join(in.Profile.Root, "chat-retired-"+freshID(t))
	if err := os.Mkdir(prior, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(prior, "retained.unknown")
	if err := os.WriteFile(file, []byte("UNKNOWN"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	visits := 0
	err := inspectPreservedProfile(ctx, in, func(preservedProfileInspection) error { visits++; return os.WriteFile(file, []byte("changed"), 0600) })
	if err == nil || visits != 1 {
		t.Fatal("opaque prior archive mutation escaped full final custody", err, visits)
	}
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != "changed" {
		t.Fatal("refusal repaired or discarded changed evidence", err)
	}
}

func TestNativeSeamPreservedProfileObservationBytes(t *testing.T) {
	for _, withFile := range []bool{true, false} {
		t.Run(fmt.Sprintf("owner-records=%t", withFile), func(t *testing.T) {
			in, _ := preservedProfileFixture(t, false, withFile)
			computer := filepath.Join(in.Profile.Root, "computer")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var access, retained string
			visits := 0
			err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
				visits++
				access = seamJSON(t, v.Access)
				if withFile != (v.Mutations != nil) || withFile == (v.EmptyMutations != nil) {
					t.Fatal("wrong mutation branch")
				}
				if withFile {
					retained = seamJSON(t, *v.Mutations)
				} else {
					retained = seamJSON(t, *v.EmptyMutations)
				}
				return nil
			})
			if err != nil || visits != 1 {
				t.Fatal(seamError(err), visits)
			}
			if want := seamDirectAccess(t, computer, in.Profile.ProfileID, in.OwnerID, in.ComputerID, in.AccessDigest); access != want {
				t.Fatalf("access observation bytes changed:\n got %s\nwant %s", access, want)
			}
			direct := ""
			root := seamMutationRoot(t, computer)
			if withFile {
				_, err = mutationrepo.InspectOwnerCompleted(ctx, root, mutationrepo.OwnerSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}, seamConvert[[]mutationrepo.ExpectedOwnerRecord](t, in.Mutations), func(v mutationrepo.OwnerInspection) error {
					direct = seamJSON(t, v)
					return nil
				})
			} else {
				err = mutationrepo.WithClosedEmptyInspection(ctx, root, func(v mutationrepo.EmptyInspection) error {
					direct = seamJSON(t, v)
					return nil
				})
			}
			if err != nil || retained != direct {
				t.Fatalf("mutation observation bytes changed: %v\n got %s\nwant %s", err, retained, direct)
			}
		})
		if t.Failed() {
			return
		}
	}
}

func TestNativeSeamPreservedProfileRefusalsAndLockOrder(t *testing.T) {
	cases := map[string]string{
		"access-digest":      "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"access-binding":     "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]",
		"missing-root":       "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nPROFILE_ROOT_REFUSED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(PROFILE_ROOT_REFUSED)[*errors.joinError(PROFILE_ROOT_REFUSED)[*errors.joinError(PROFILE_ROOT_REFUSED)[*profile.Failure(PROFILE_ROOT_REFUSED)[profile.Code(PROFILE_ROOT_REFUSED)]]]]]]]]",
		"expected-record":    "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_STORE_NOT_OWNER_COMPLETED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_STORE_NOT_OWNER_COMPLETED)[*errors.joinError(COMPUTER_MUTATION_STORE_NOT_OWNER_COMPLETED)[*errors.joinError(COMPUTER_MUTATION_STORE_NOT_OWNER_COMPLETED)[*mutation.Failure(COMPUTER_MUTATION_STORE_NOT_OWNER_COMPLETED)]]]]]]]",
		"access-and-records": "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"late-chat":          "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCHAT_HANDOFF_STORE_UNAVAILABLE\nCHAT_RESULT_STORAGE_REFUSED\nCHAT_HANDOFF_REFUSED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(CHAT_HANDOFF_STORE_UNAVAILABLE\nCHAT_RESULT_STORAGE_REFUSED\nCHAT_HANDOFF_REFUSED)[*errors.joinError(CHAT_HANDOFF_STORE_UNAVAILABLE\nCHAT_RESULT_STORAGE_REFUSED\nCHAT_HANDOFF_REFUSED)[*errors.joinError(CHAT_HANDOFF_STORE_UNAVAILABLE\nCHAT_RESULT_STORAGE_REFUSED\nCHAT_HANDOFF_REFUSED)[*errors.joinError(CHAT_HANDOFF_STORE_UNAVAILABLE\nCHAT_RESULT_STORAGE_REFUSED\nCHAT_HANDOFF_REFUSED)[*handoff.Failure(CHAT_HANDOFF_STORE_UNAVAILABLE)[handoff.Code(CHAT_HANDOFF_STORE_UNAVAILABLE)]; result.Code(CHAT_RESULT_STORAGE_REFUSED); handoff.Code(CHAT_HANDOFF_REFUSED)]]]]]]]]",
	}
	for _, kind := range []string{"access-digest", "access-binding", "missing-root", "expected-record", "access-and-records", "late-chat"} {
		t.Run(kind, func(t *testing.T) {
			in, _ := preservedProfileFixture(t, false)
			switch kind {
			case "access-digest":
				in.AccessDigest[0]++
			case "access-binding":
				in.ComputerID = "other-computer"
			case "missing-root":
				if err := os.RemoveAll(filepath.Join(in.Profile.Root, "computer", "mutations")); err != nil {
					t.Fatal(err)
				}
			case "expected-record":
				in.Mutations[0].SHA256 = strings.Repeat("f", 64)
			case "access-and-records":
				in.AccessDigest[0]++
				in.Mutations[0].SHA256 = strings.Repeat("f", 64)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			visits := 0
			err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
				visits++
				if kind == "late-chat" {
					if err := os.WriteFile(filepath.Join(v.Chat.Path, "late-unknown"), []byte("retained"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			})
			wantVisits := 0
			if kind == "late-chat" {
				wantVisits = 1
			}
			if got := seamError(err); got != cases[kind] || visits != wantVisits {
				t.Fatalf("refusal changed: %q visits=%d", got, visits)
			}
		})
	}
}
