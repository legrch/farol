//go:build darwin || linux

package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// New disposable profile; terminatedProfileNativeFixture retains every root,
// even on known success. Actual
// NativeRuntime/Retire/ACK/recorder/store owners are used, but child exit, host
// drain, Settings and completed File receipts are explicit fixtures. This cannot
// qualify an installed app, helper restore, real file effect or process closure.
func terminatedProfileNativeFixture(t *testing.T, ancestor bool) terminatedProfileInspectionInput {
	t.Helper()
	return terminatedProfileNativeFixtureRetained(t, ancestor, true)
}

// terminatedProfileNativeFixtureRemoved is the same fixture whose root is
// removed after the test's owners closed, but only on a known success: a
// failed test keeps its root as evidence.
func terminatedProfileNativeFixtureRemoved(t *testing.T, ancestor bool) terminatedProfileInspectionInput {
	t.Helper()
	return terminatedProfileNativeFixtureRetained(t, ancestor, false)
}

func terminatedProfileNativeFixtureRetained(t *testing.T, ancestor, retain bool) terminatedProfileInspectionInput {
	t.Helper()
	if !*ingressNative {
		t.Skip("requires explicit Lead -ingress-native lane")
	}
	base, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(base, "farol-terminated-profile-")
	if err != nil {
		t.Fatal(err)
	}
	if !retain {
		// Registered first, so it runs after every owner the fixture and the
		// test register later has closed.
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("fixture_root=%s retained=true reason=test_failed", root)
				return
			}
			if err := os.RemoveAll(root); err != nil {
				t.Errorf("fixture_root=%s removal failed: %v", root, err)
			}
		})
	}
	t.Logf("fixture_root=%s retained=%t terminal=synthetic process_closure=unproven", root, retain)
	for _, name := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "computer", "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	var identity unix.Stat_t
	if err := unix.Lstat(root, &identity); err != nil {
		t.Fatal(err)
	}
	launch := NativeLaunch{Profile: profile.Binding{ProfileID: freshEmptyRecoveryFixtureUUID(t), Root: root, Device: uint64(identity.Dev), Inode: identity.Ino}, OwnerID: "owner", ComputerID: freshEmptyRecoveryFixtureUUID(t), Home: root, StoreMode: "create", SettingsMutations: true}
	cycles := 1
	if ancestor {
		cycles = 2
	}
	var last wire.CoreTerminalObservation
	for n := 1; n <= cycles; n++ {
		generation := fmt.Sprintf("fixture-generation-%d", n)
		launch.HostLifetimeID, launch.ChildLaunchID = fmt.Sprintf("fixture-host-%d", n), fmt.Sprintf("fixture-child-%d", n)
		runtime, err := NewNativeRuntime(context.Background(), launch, generation, BuildID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := runtime.Close(); err != nil {
				t.Error(err)
			}
		})
		withDeliveryStore(t, runtime, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}})
		prepared := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: fmt.Sprintf("fixture-handoff-%d", n)})
		var publication wire.CoreRetirementPrepared
		if prepared.Status != "ok" || json.Unmarshal(prepared.Data, &publication) != nil {
			t.Fatal("original preparation refused", prepared.Status)
		}
		ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
		var known wire.CoreRetirementAcknowledged
		if ack.Status != "ok" || json.Unmarshal(ack.Data, &known) != nil {
			t.Fatal("original ACK refused", ack.Status)
		}
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
		last = wire.CoreTerminalObservation{HandoffId: known.HandoffId, ReceiptDigest: known.ReceiptDigest, AckDigest: known.AckDigest, BackendGeneration: generation, HostLifetimeId: launch.HostLifetimeID, ChildLaunchId: launch.ChildLaunchID, ExitCode: "0", Signal: "", Forced: false}
		if err := recordNativeTerminal(context.Background(), launch.Profile, last, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
			t.Fatal(err)
		}
		launch.StoreMode, launch.PreviousHostDrainConfirmed = "open", true // Explicit fixture; not process proof.
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := qualified.Close(); err != nil {
			t.Error(err)
		}
	})
	computer, chat, err := qualified.Roots()
	if err != nil {
		t.Fatal(err)
	}
	h, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(launch, chat), journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: last.BackendGeneration})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	hv, err := h.Observation()
	if err != nil || h.Verify() != nil {
		t.Fatal("fixture original head unavailable", err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	ackRaw, err := hex.DecodeString(last.AckDigest)
	if err != nil || len(ackRaw) != 32 {
		t.Fatal("original ACK digest malformed", err)
	}
	in := terminatedProfileInspectionInput{Profile: recovery.RecoveryProfile(launch.Profile), Publication: hv.Publication, KnownACKDigest: [32]byte(ackRaw), OwnerID: launch.OwnerID, ComputerID: launch.ComputerID}
	m, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, kind := range []domain.Kind{domain.WriteKind, domain.EditKind} {
		operation := string(kind) + "-fixture"
		b := domain.Binding{Identity: domain.Identity{Scope: domain.ScopeConnector, OperationID: operation, OwnerID: launch.OwnerID, ProfileID: launch.Profile.ProfileID, ComputerID: launch.ComputerID}, WorkspaceID: "synthetic", ComputerGeneration: 1, RelativePath: operation + ".md", RequestDigest: strings.Repeat("a", 64), Connector: domain.ConnectorOrigin{BuildID: BuildID, BackendGeneration: last.BackendGeneration, RuntimeID: "synthetic-runtime", ConnectorGeneration: 1, SessionID: "synthetic-session", TaskID: "synthetic-task", ParticipantID: "synthetic-participant", TurnID: "synthetic-turn", CallID: operation, TaskEpoch: 1, Generation: 1, Operation: kind}}
		prepared, err := domain.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Admit(context.Background(), prepared); err != nil {
			t.Fatal(err)
		}
		receipt := domain.Receipt{Operation: kind, RelativePath: b.RelativePath, Bytes: 1, AfterSHA256: strings.Repeat("b", 64)}
		if kind == domain.EditKind {
			before := strings.Repeat("c", 64)
			receipt.BeforeSHA256, receipt.Replacements = &before, 1
		}
		complete, err := prepared.Complete(receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Save(context.Background(), complete); err != nil {
			t.Fatal(err)
		}
		keyInput, err := json.Marshal([]string{"external-connector-v3", operation, launch.OwnerID, launch.Profile.ProfileID, launch.ComputerID})
		if err != nil {
			t.Fatal(err)
		}
		keySHA := sha256.Sum256(keyInput)
		key := hex.EncodeToString(keySHA[:]) + ".json"
		raw, err := os.ReadFile(filepath.Join(computer.Path, "mutations", key))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(raw)
		in.Mutations = append(in.Mutations, recovery.ComputerSettledRecord{Key: key, SHA256: hex.EncodeToString(digest[:]), Binding: seamConvert[recovery.ComputerMutationBinding](t, b)})
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(computer.Path, "computer-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	in.AccessDigest = sha256.Sum256(raw)
	if err := qualified.Close(); err != nil {
		t.Fatal(err)
	}
	return in
}

type terminatedProfileNativeEntry struct {
	Device, Inode uint64
	UID, Mode     uint32
	Size          int64
	Digest        [32]byte
}

func terminatedProfileNativeInventory(t *testing.T, root string) map[string]terminatedProfileNativeEntry {
	t.Helper()
	values := make(map[string]terminatedProfileNativeEntry)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			return err
		}
		v := terminatedProfileNativeEntry{Device: uint64(s.Dev), Inode: s.Ino, UID: s.Uid, Mode: uint32(s.Mode), Size: s.Size}
		if !entry.IsDir() {
			if uint32(s.Mode)&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 {
				return fmt.Errorf("unexpected fixture object")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			v.Digest = sha256.Sum256(raw)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		values[rel] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func TestNativeTerminatedProfileInspectionOriginalOwnersAndExactClaims(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		t.Run(fmt.Sprintf("ancestor=%t", ancestor), func(t *testing.T) {
			in := terminatedProfileNativeFixture(t, ancestor)
			before := terminatedProfileNativeInventory(t, in.Profile.Root)
			calls := 0
			err := inspectTerminatedProfile(context.Background(), in, func(v terminatedProfileInspection) error {
				calls++
				steps := 3
				if ancestor {
					steps = 7
				}
				if v.Scope != (journal.Scope{ProfileID: in.Profile.ProfileID, BackendGeneration: in.Publication.Binding.BackendGeneration}) || v.HandoffSteps != steps || v.LifecycleDigest != in.Publication.ReceiptDigest || v.Access.Digest != in.AccessDigest || v.HandoffDigest == ([32]byte{}) || len(v.Retained.Retained) != 2 {
					t.Fatal("joined metadata differs")
				}
				if err := accessrepo.WithClosedInspection(context.Background(), v.Computer.Path, accessrepo.Binding(v.Access.Binding), in.AccessDigest, func(accessrepo.ClosedInspection) error { t.Fatal("visitor lost access lock"); return nil }); err == nil {
					t.Fatal("visitor lost access lock")
				}
				if lease, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(NativeLaunch{Profile: profile.Binding(in.Profile)}, profile.Root(v.Chat)), v.Scope); err == nil {
					lease.Close()
					t.Fatal("visitor lost handoff claim")
				}
				if _, err := mutationrepo.InspectSettled(context.Background(), mutationrepo.Root(v.Retained.Root), mutationrepo.SettledSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}, seamConvert[[]mutationrepo.ExpectedSettledRecord](t, in.Mutations), func(mutationrepo.SettledInspection) error { t.Fatal("visitor lost mutation writer lock"); return nil }); err == nil {
					t.Fatal("overlapping mutation inspection accepted")
				}
				return nil
			})
			if err != nil || calls != 1 {
				t.Fatal("normal closed inspection refused", err, calls)
			}
			if !reflect.DeepEqual(before, terminatedProfileNativeInventory(t, in.Profile.Root)) {
				t.Fatal("inspection changed original profile bytes/identities")
			}
			if err := inspectTerminatedProfile(context.Background(), in, func(terminatedProfileInspection) error { return nil }); err != nil {
				t.Fatal("inspection leaked original claim", err)
			}
		})
		if t.Failed() {
			return
		}
	}
}

func TestNativeTerminatedProfileInspectionRefusesAndPreserves(t *testing.T) {
	for _, kind := range []string{"selected-ack", "selected-publication", "access-digest", "mutation-digest", "unknown", "task-entry", "chat-staging", "late-task", "cancelled-visitor"} {
		t.Run(kind, func(t *testing.T) {
			in := terminatedProfileNativeFixture(t, true)
			switch kind {
			case "selected-ack":
				in.KnownACKDigest[0]++
			case "selected-publication":
				in.Publication.Binding.ChildLaunchID = "other-original"
			case "access-digest":
				in.AccessDigest[0]++
			case "mutation-digest":
				in.Mutations[0].SHA256 = strings.Repeat("f", 64)
			case "unknown":
				if err := os.WriteFile(filepath.Join(in.Profile.Root, "chat", "chat-handoff.unknown"), []byte("synthetic unknown"), 0600); err != nil {
					t.Fatal(err)
				}
			case "task-entry":
				if err := os.WriteFile(filepath.Join(in.Profile.Root, "task", "unexpected"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "chat-staging":
				if err := os.WriteFile(filepath.Join(in.Profile.Root, "chat", ".chat-handoff-staging"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := terminatedProfileNativeInventory(t, in.Profile.Root)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			err := inspectTerminatedProfile(ctx, in, func(terminatedProfileInspection) error {
				calls++
				if kind == "late-task" {
					if err := os.WriteFile(filepath.Join(in.Profile.Root, "task", "late"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					before = terminatedProfileNativeInventory(t, in.Profile.Root)
				}
				if kind == "cancelled-visitor" {
					cancel()
				}
				return nil
			})
			wantCalls := 0
			if kind == "late-task" || kind == "cancelled-visitor" {
				wantCalls = 1
			}
			if err == nil || calls != wantCalls {
				t.Fatal("unsettled/unjoined profile accepted", err, calls)
			}
			if !reflect.DeepEqual(before, terminatedProfileNativeInventory(t, in.Profile.Root)) {
				t.Fatal("refusal changed retained original profile")
			}
		})
		if t.Failed() {
			return
		}
	}
}

func seamTerminatedSettled(t *testing.T, in terminatedProfileInspectionInput) string {
	t.Helper()
	return seamDirectSettled(t, filepath.Join(in.Profile.Root, "computer"), emptyRecoveryInspectionInput{Profile: emptyRecoveryProfile(in.Profile), OwnerID: in.OwnerID, ComputerID: in.ComputerID, Mutations: in.Mutations})
}

func TestNativeSeamTerminatedProfileObservationAndOutputBytes(t *testing.T) {
	in := terminatedProfileNativeFixture(t, false)
	computer := filepath.Join(in.Profile.Root, "computer")
	var access, retained string
	var handoffDigest, resultDigest [32]byte
	visits := 0
	err := inspectTerminatedProfile(context.Background(), in, func(v terminatedProfileInspection) error {
		visits++
		access, retained = seamJSON(t, v.Access), seamJSON(t, v.Retained)
		handoffDigest, resultDigest = v.HandoffDigest, v.ResultClaimDigest
		return nil
	})
	if err != nil || visits != 1 {
		t.Fatal(seamError(err), visits)
	}
	if want := seamDirectAccess(t, computer, in.Profile.ProfileID, in.OwnerID, in.ComputerID, in.AccessDigest); access != want {
		t.Fatalf("access observation bytes changed:\n got %s\nwant %s", access, want)
	}
	if want := seamTerminatedSettled(t, in); retained != want {
		t.Fatalf("mutation observation bytes changed:\n got %s\nwant %s", retained, want)
	}
	profile := in.Profile
	in.Profile = recovery.RecoveryProfile{}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
	var out, diagnostics bytes.Buffer
	if code := Run(append([]string{"inspect-terminated-profile"}, args...), io.NopCloser(bytes.NewReader(raw)), inspectionBufferCloser{&out}, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatal(code, diagnostics.String())
	}
	root := func(name string) string {
		var s unix.Stat_t
		if err := unix.Lstat(filepath.Join(profile.Root, name), &s); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`{"device":"%d","inode":"%d"}`, s.Dev, s.Ino)
	}
	var rows []string
	for _, r := range seamSortedRetained(t, in.Mutations) {
		rows = append(rows, fmt.Sprintf(`{"key":%q,"sha256":%q}`, r.Key, r.SHA256))
	}
	expected := fmt.Sprintf(`{"schema":"farol-terminated-profile-inspection/1","inspectionBuildId":%q,"profileId":%q,"profileRoot":{"device":"%d","inode":"%d"},"computerRoot":%s,"chatRoot":%s,"taskRoot":%s,"observedChatGeneration":%q,"chatHandoffSha256":%q,"chatLifecycleSha256":%q,"computerAccessSha256":%q,"emptyResultClaimSha256":%q,"emptyHandoffSteps":3,"retainedMutationResults":[%s],"recoveryAuthorized":false}`+"\n",
		BuildID, profile.ProfileID, profile.Device, profile.Inode, root("computer"), root("chat"), root("task"), in.Publication.Binding.BackendGeneration, hex.EncodeToString(handoffDigest[:]), hex.EncodeToString(in.Publication.ReceiptDigest[:]), hex.EncodeToString(in.AccessDigest[:]), hex.EncodeToString(resultDigest[:]), strings.Join(rows, ","))
	if out.String() != expected {
		t.Fatalf("command bytes changed:\n got %q\nwant %q", out.String(), expected)
	}
}

func TestNativeSeamTerminatedProfileRefusalsAndLockOrder(t *testing.T) {
	cases := map[string]string{
		"access-digest":      "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"access-binding":     "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]",
		"missing-root":       "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_STORE_UNAVAILABLE)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_STORE_UNAVAILABLE)[*errors.joinError(COMPUTER_MUTATION_STORE_UNAVAILABLE)[*errors.joinError(COMPUTER_MUTATION_STORE_UNAVAILABLE)[*mutation.Failure(COMPUTER_MUTATION_STORE_UNAVAILABLE)]]]]]]]",
		"expected-record":    "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_STORE_NOT_SETTLED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_STORE_NOT_SETTLED)[*errors.joinError(COMPUTER_MUTATION_STORE_NOT_SETTLED)[*errors.joinError(COMPUTER_MUTATION_STORE_NOT_SETTLED)[*mutation.Failure(COMPUTER_MUTATION_STORE_NOT_SETTLED)]]]]]]]",
		"access-and-records": "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"late-chat":          "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*mutation.Failure(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)]]]]]]]",
	}
	for _, kind := range []string{"access-digest", "access-binding", "missing-root", "expected-record", "access-and-records", "late-chat"} {
		t.Run(kind, func(t *testing.T) {
			in := terminatedProfileNativeFixture(t, false)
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
			visits := 0
			err := inspectTerminatedProfile(context.Background(), in, func(v terminatedProfileInspection) error {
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

// inspect-terminated-profile through Run: the exact selection succeeds with
// one line and no diagnostic. A crossed known ACK digest, a crossed original
// publication or an unknown Chat entry exits 1 with
// TERMINATED_PROFILE_INSPECTION_REFUSED and nothing on stdout. Every return
// leaves the profile bytes and identities and the descriptor table as it
// found them.
func TestNativeTerminatedProfileCommandDescriptorsAndCrossedACK(t *testing.T) {
	for _, kind := range []string{"success", "crossed-ack", "crossed-receipt", "crossed-child", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			in := terminatedProfileNativeFixtureRemoved(t, false)
			switch kind {
			case "crossed-ack":
				in.KnownACKDigest[0]++
			case "crossed-receipt":
				in.Publication.ReceiptDigest[0]++
			case "crossed-child":
				in.Publication.Binding.ChildLaunchID = "other-original"
			case "unknown":
				if err := os.WriteFile(filepath.Join(in.Profile.Root, "chat", "chat-handoff.unknown"), []byte("synthetic unknown"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			profile := in.Profile
			in.Profile = recovery.RecoveryProfile{}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"inspect-terminated-profile", "--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
			inventory := terminatedProfileNativeInventory(t, profile.Root)
			var out, diagnostics bytes.Buffer
			before, beforeErr := preservedDescriptors()
			code := Run(args, io.NopCloser(bytes.NewReader(raw)), inspectionBufferCloser{&out}, &diagnostics)
			after, afterErr := preservedDescriptors()
			if beforeErr != nil || afterErr != nil {
				t.Fatal(beforeErr, afterErr)
			}
			requireSameDescriptors(t, before, after, nil)
			if !reflect.DeepEqual(inventory, terminatedProfileNativeInventory(t, profile.Root)) {
				t.Fatal("command changed the original profile")
			}
			if kind == "success" {
				if code != 0 || diagnostics.Len() != 0 || bytes.Count(out.Bytes(), []byte("\n")) != 1 || !strings.HasPrefix(out.String(), `{"schema":"farol-terminated-profile-inspection/1",`) {
					t.Fatal(code, diagnostics.String(), out.String())
				}
				return
			}
			if code != 1 || out.Len() != 0 || diagnostics.String() != "TERMINATED_PROFILE_INSPECTION_REFUSED\n" {
				t.Fatalf("exit %d, stdout %q, diagnostics %q", code, out.String(), diagnostics.String())
			}
		})
		if t.Failed() {
			return
		}
	}
}
