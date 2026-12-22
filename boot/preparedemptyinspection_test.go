//go:build darwin

package boot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	policy "github.com/legrch/farol/modules/chat/app/services/handoff"
	recoverydomain "github.com/legrch/farol/modules/chat/domain/recovery"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	lifecyclerepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/results"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

type (
	preparedEmptyInspectionInput = chatport.PreparedEmptyInput
	preparedEmptyInspection      = chatport.PreparedEmptyInspection
)

// Test-only shims over the moved prepared inspection, composed as boot
// composes it.
var (
	preparedEmptyPendingMatches = recoverynative.PendingMatches
	preparedEmptyChatNames      = recoverydomain.ChatNames
)

// recoveryAcknowledgement spells a wire acknowledgement as the port value
// whose JSON it shares.
func recoveryAcknowledgement(a wire.CoreRetirementAcknowledged) chatport.RecoveryAcknowledgement {
	return chatport.RecoveryAcknowledgement{HandoffID: a.HandoffId, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest}
}

func preparedEmptyInputValid(in preparedEmptyInspectionInput) bool {
	return emptyrecovery.ValidPrepared(in, desktop.ValidID, recoverynative.Profiles{})
}

func inspectPreparedEmptyRecovery(ctx context.Context, in preparedEmptyInspectionInput, visit func(preparedEmptyInspection) error) error {
	_, err := chatRecovery().InspectPrepared(ctx, emptyrecovery.InspectPreparedCommand{Input: in, Visit: visit})
	return err
}

func preparedEmptyObservation(in preparedEmptyInspectionInput, chat profile.Root, head *chatport.HandoffHead, life *lifecyclerepo.Inspection, result results.ClosedInspection, files map[string]emptyRecoveryFile) (preparedEmptyInspection, error) {
	var inspected *chatport.RecoveryLifecycleInspection
	if life != nil {
		inspected = &chatport.RecoveryLifecycleInspection{Scope: life.Scope, Root: life.Root, SnapshotDigest: life.SnapshotDigest, WriteCount: life.WriteCount, TurnCount: life.TurnCount, Incarnations: life.Incarnations}
		if life.Retirement != nil {
			inspected.Retirement = &chatport.RecoveryLifecycleRetirement{PreviousRevision: life.Retirement.PreviousRevision, Revision: life.Retirement.Revision, TurnCount: life.Retirement.TurnCount}
		}
	}
	converted := make(map[string]chatport.RecoveryFile, len(files))
	for name, file := range files {
		converted[name] = chatport.RecoveryFile(file)
	}
	return emptyrecovery.PreparedObservation(in, chatport.RecoveryRoot(chat), head, inspected, chatport.RecoveryResultsObservation{Scope: result.Scope, Root: result.Root, StorageRoot: result.StorageRoot, ClaimDigest: result.ClaimDigest, ResultCount: result.ResultCount}, converted, policy.RecordValidator{}, BuildID)
}

// CPU-only selected bytes and metadata. No profile, native claim, preservation,
// original runtime ACK, child facts or recovery effects are established here.
func preparedEmptyPureFixture(t *testing.T) (preparedEmptyInspectionInput, profile.Root, *chatport.HandoffHead, *lifecyclerepo.Inspection, results.ClosedInspection, map[string]emptyRecoveryFile) {
	t.Helper()
	parent := chatport.JournalRoot{Device: 1, Inode: 2, OwnerUID: 501}
	old := chatport.JournalRoot{Device: 1, Inode: 3, OwnerUID: 501}
	current := chatport.HandoffBinding{ProfileID: "profile", BackendGeneration: "failed-current", BuildID: "old-build", HostLifetimeID: "failed-host", ChildLaunchID: "failed-child", ParentRoot: parent, ChatRoot: old}
	original := emptyRecoveryInspectionInput{Profile: emptyRecoveryProfile{ProfileID: "profile", Root: "/private/tmp/synthetic/Farol Dev/farol-state/go-core", Device: 1, Inode: 2}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{1}, Mutations: make([]chatport.ComputerSettledRecord, 2), Selection: chatport.EmptyRecoverySelection{OperationID: "835a913b-bc20-42c6-bf56-9b83852cde3c", Current: current, HeadDigest: [32]byte{2}, LifecycleDigest: [32]byte{3}, Next: chatport.JournalScope{ProfileID: "profile", BackendGeneration: "original-maintenance"}, BuildID: "original-preparation-build", HostLifetimeID: "original-maintenance-host", ChildLaunchID: "original-maintenance-child"}}
	pending, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	in := preparedEmptyInspectionInput{Original: original, PendingSHA: sha256.Sum256(pending), OriginalSteps: 4}
	chat := profile.Root{Path: original.Profile.Root + "/chat", ProfileID: "profile", Device: 1, Inode: 4, OwnerUID: 501, Mode: 0700}
	root := chatport.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	binding := chatport.HandoffBinding{ProfileID: "profile", BackendGeneration: original.Selection.Next.BackendGeneration, BuildID: original.Selection.BuildID, HostLifetimeID: original.Selection.HostLifetimeID, ChildLaunchID: original.Selection.ChildLaunchID, ParentRoot: parent, ChatRoot: root}
	receipt := chatport.RetirementReceipt{Write: chatport.RetirementWrite{Scope: original.Selection.Next, Root: root, Revision: 1, Turns: []chatport.RetirementTurn{}}, PublicationDigest: [32]byte{9}}
	publication := chatport.HandoffPublication{Binding: binding, HandoffID: original.Selection.OperationID, ReceiptDigest: receipt.PublicationDigest}
	record := chatport.HandoffRecord{Version: 1, Stage: chatport.HandoffAcknowledged, Origin: chatport.HandoffLiveOwner, Publication: publication, Receipt: receipt, ACK: &chatport.HandoffACK{Publication: publication}}
	raw, err := json.Marshal(record)
	if err != nil || policy.ValidateRecord(record) != nil {
		t.Fatal("invalid pure ACK fixture", err)
	}
	head := &chatport.HandoffHead{Record: &record, Digest: sha256.Sum256(raw), EmptyRetirementChain: true}
	life := &lifecyclerepo.Inspection{Scope: original.Selection.Next, Root: root, SnapshotDigest: receipt.PublicationDigest, Version: 1, Incarnations: []string{original.Selection.Next.BackendGeneration}, Retirement: &lifecyclerepo.InspectionRetirement{Revision: 1}}
	result := results.ClosedInspection{Scope: original.Selection.Next, Root: root, StorageRoot: chatport.JournalRoot{Device: 1, Inode: 5, OwnerUID: 501}, ClaimDigest: [32]byte{8}}
	files := map[string]emptyRecoveryFile{"chat-lifecycle.json": {Device: 1, Inode: 10, Mode: 0100600, OwnerUID: 501, SHA256: original.Selection.LifecycleDigest}}
	return in, chat, head, life, result, files
}

func TestPreparedEmptyInspectionPurePendingExactCanonicalOriginal(t *testing.T) {
	in, _, _, _, _, _ := preparedEmptyPureFixture(t)
	raw, _ := json.Marshal(in.Original)
	if !preparedEmptyPendingMatches(raw, in) || !preparedEmptyInputValid(in) {
		t.Fatal("exact original refused")
	}
	for _, kind := range []string{"sha", "original", "alias", "duplicate", "whitespace", "trailing", "unknown", "malformed", "overflow"} {
		t.Run(kind, func(t *testing.T) {
			selected, changed := in, append([]byte{}, raw...)
			switch kind {
			case "sha":
				selected.PendingSHA[0]++
			case "original":
				selected.Original.Selection.ChildLaunchID = "different"
			case "alias":
				changed = []byte(strings.Replace(string(raw), `"OwnerID"`, `"ownerid"`, 1))
			case "duplicate":
				changed = append([]byte(`{"OwnerID":"other",`), raw[1:]...)
			case "whitespace":
				changed = append(changed, ' ')
			case "trailing":
				changed = append(changed, []byte(" {}")...)
			case "unknown":
				changed = append([]byte(`{"Unknown":true,`), raw[1:]...)
			case "malformed":
				changed = []byte("{")
			case "overflow":
				changed = []byte(strings.Repeat(" ", 65537))
			}
			if kind != "sha" && kind != "original" {
				selected.PendingSHA = sha256.Sum256(changed)
			}
			if preparedEmptyPendingMatches(changed, selected) {
				t.Fatal("noncanonical or mismatched pending accepted")
			}
		})
	}
}

func TestPreparedEmptyInspectionPureObservationBuildAndDiagnostic(t *testing.T) {
	in, chat, head, life, result, files := preparedEmptyPureFixture(t)
	v, err := preparedEmptyObservation(in, chat, head, life, result, files)
	if err != nil || v.ObserverBuildID != BuildID || v.Publication.Binding.BuildID != in.Original.Selection.BuildID || v.ObserverBuildID == v.Publication.Binding.BuildID || v.NewChatRoot == in.Original.Selection.Current.ChatRoot || v.Acknowledgement.AckDigest != hex.EncodeToString(head.Digest[:]) || v.LifecycleSHA != hex.EncodeToString(life.SnapshotDigest[:]) {
		t.Fatal("observer/original identity or canonical ACK differs", err)
	}
	// Inventory digest binds all retained metadata, independent of map order.
	files["second"] = emptyRecoveryFile{Device: 1, Inode: 11, SHA256: [32]byte{4}}
	changed, err := preparedEmptyObservation(in, chat, head, life, result, files)
	if err != nil || changed.ArchiveDigest == v.ArchiveDigest {
		t.Fatal("full archive inventory not bound", err)
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil || len(fields) != 8 {
		t.Fatal("diagnostic surface broadened")
	}
	for _, field := range []string{"schema", "observerBuildId", "profileId", "publication", "acknowledgement", "lifecycleSHA", "archiveInventoryDigest", "newChatRoot"} {
		if _, ok := fields[field]; !ok {
			t.Fatal("missing diagnostic field", field)
		}
	}
	for _, forbidden := range []string{in.Original.Profile.Root, `"Receipt":`, `"Terminal":`, `"Consumption":`, "PreviousHostDrainConfirmed", "recoveryAuthorized", "originalClosed", "originalAcknowledged"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("authority or unnecessary private bytes exposed", forbidden)
		}
	}
	if _, ok := any(v).(chatport.CleanRetirement); ok {
		t.Fatal("diagnostic became origin proof")
	}
	v.Publication.Binding.ChildLaunchID = "caller-mutated"
	if head.Record.Publication.Binding.ChildLaunchID != in.Original.Selection.ChildLaunchID {
		t.Fatal("visitor DTO aliases canonical record")
	}
}

func TestPreparedEmptyInspectionPureObservationRefusals(t *testing.T) {
	for _, kind := range []string{"old-root", "profile", "id", "build", "host", "child", "generation", "head-digest", "terminal", "consumption", "nonempty-chain", "lifecycle-scope", "lifecycle-root", "lifecycle-sha", "write", "turn", "incarnation", "retirement", "retirement-turn", "retirement-revision", "result", "result-scope", "result-root", "result-storage"} {
		t.Run(kind, func(t *testing.T) {
			in, chat, head, life, result, files := preparedEmptyPureFixture(t)
			switch kind {
			case "old-root":
				chat.Inode = in.Original.Selection.Current.ChatRoot.Inode
			case "profile":
				chat.ProfileID = "other"
			case "id":
				in.Original.Selection.OperationID = "other"
			case "build":
				in.Original.Selection.BuildID = "other"
			case "host":
				in.Original.Selection.HostLifetimeID = "other"
			case "child":
				in.Original.Selection.ChildLaunchID = "other"
			case "generation":
				in.Original.Selection.Next.BackendGeneration = "other"
			case "head-digest":
				head.Digest[0]++
			case "terminal":
				head.Record.Terminal = &chatport.HandoffTerminal{}
			case "consumption":
				head.Record.Consumption = &chatport.HandoffConsumption{}
			case "nonempty-chain":
				head.EmptyRetirementChain = false
			case "lifecycle-scope":
				life.Scope.BackendGeneration = "other"
			case "lifecycle-root":
				life.Root.Inode++
			case "lifecycle-sha":
				life.SnapshotDigest[0]++
			case "write":
				life.WriteCount++
			case "turn":
				life.TurnCount++
			case "incarnation":
				life.Incarnations = append(life.Incarnations, "other")
			case "retirement":
				life.Retirement = nil
			case "retirement-turn":
				life.Retirement.TurnCount++
			case "retirement-revision":
				life.Retirement.Revision++
			case "result":
				result.ResultCount++
			case "result-scope":
				result.Scope.BackendGeneration = "other"
			case "result-root":
				result.Root.Inode++
			case "result-storage":
				result.StorageRoot = result.Root
			}
			if v, err := preparedEmptyObservation(in, chat, head, life, result, files); err == nil || v != (preparedEmptyInspection{}) {
				t.Fatal("unsafe metadata qualified", err)
			}
		})
	}
}

func TestPreparedEmptyInspectionPureInputRefusesBeforeIO(t *testing.T) {
	in, _, _, _, _, _ := preparedEmptyPureFixture(t)
	for _, kind := range []string{"steps-zero", "steps-overflow", "pending", "profile", "operation", "generation", "host", "child", "mutations", "access", "head", "lifecycle"} {
		t.Run(kind, func(t *testing.T) {
			bad := in
			switch kind {
			case "steps-zero":
				bad.OriginalSteps = 0
			case "steps-overflow":
				bad.OriginalSteps = 1025
			case "pending":
				bad.PendingSHA = [32]byte{}
			case "profile":
				bad.Original.Profile = emptyRecoveryProfile{}
			case "operation":
				bad.Original.Selection.OperationID = "../../other"
			case "generation":
				bad.Original.Selection.Next.BackendGeneration = bad.Original.Selection.Current.BackendGeneration
			case "host":
				bad.Original.Selection.HostLifetimeID = bad.Original.Selection.Current.HostLifetimeID
			case "child":
				bad.Original.Selection.ChildLaunchID = bad.Original.Selection.Current.ChildLaunchID
			case "mutations":
				bad.Original.Mutations = bad.Original.Mutations[:1]
			case "access":
				bad.Original.AccessDigest = [32]byte{}
			case "head":
				bad.Original.Selection.HeadDigest = [32]byte{}
			case "lifecycle":
				bad.Original.Selection.LifecycleDigest = [32]byte{}
			}
			if preparedEmptyInputValid(bad) || inspectPreparedEmptyRecovery(context.Background(), bad, func(preparedEmptyInspection) error { t.Fatal("invalid input reached native visitor"); return nil }) == nil {
				t.Fatal("unsafe input accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, ctx} {
		if inspectPreparedEmptyRecovery(ctx, in, func(preparedEmptyInspection) error { t.Fatal("cancelled input reached native visitor"); return nil }) == nil {
			t.Fatal("cancelled input accepted")
		}
	}
	if inspectPreparedEmptyRecovery(context.Background(), in, nil) == nil {
		t.Fatal("nil visitor accepted")
	}
	for _, steps := range []int{1, 1024} {
		in.OriginalSteps = steps
		if !preparedEmptyInputValid(in) || len(preparedEmptyChatNames(steps)) != 2*steps+4 {
			t.Fatal("original namespace budget differs")
		}
	}
}

// Native prepared fixture: the original empty fixture plus its real preparation
// with an explicit host ACK double. Its limits are emptyRecoveryFixture's.
func seamPreparedFixture(t *testing.T) (preparedEmptyInspectionInput, chatport.HandoffPublication, wire.CoreRetirementAcknowledged) {
	t.Helper()
	in := emptyRecoveryFixture(t)
	var publication chatport.HandoffPublication
	ack, err := prepareEmptyRecovery(context.Background(), in, func(p chatport.HandoffPublication) error { publication = p; return nil })
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(emptyRecoveryPendingPath(in.Profile.Root))
	if err != nil {
		t.Fatal(err)
	}
	return preparedEmptyInspectionInput{Original: in, PendingSHA: sha256.Sum256(raw), OriginalSteps: 4}, publication, ack
}

func seamTamperRecord(t *testing.T, in preparedEmptyInspectionInput) {
	t.Helper()
	path := filepath.Join(in.Original.Profile.Root, "computer", "mutations", in.Original.Mutations[0].Key)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSeamPreparedEmptyObservationBytes(t *testing.T) {
	in, publication, ack := seamPreparedFixture(t)
	visits := 0
	var observed string
	err := inspectPreparedEmptyRecovery(context.Background(), in, func(v preparedEmptyInspection) error {
		visits++
		observed = seamJSON(t, v)
		return nil
	})
	if err != nil || visits != 1 {
		t.Fatal(seamError(err), visits)
	}
	root := in.Original.Profile.Root
	var chat unix.Stat_t
	if err := unix.Lstat(filepath.Join(root, "chat"), &chat); err != nil {
		t.Fatal(err)
	}
	life, err := lifecyclerepo.Inspect(context.Background(), lifecyclerepo.Root{Path: filepath.Join(root, "chat"), ProfileID: in.Original.Profile.ProfileID, Device: uint64(chat.Dev), Inode: chat.Ino, OwnerUID: chat.Uid}, lifecyclerepo.Limits{Bytes: 1048576, Records: 4096})
	if err != nil {
		t.Fatal(err)
	}
	old := in.Original.Selection.Current.ChatRoot
	files, err := emptyRecoveryArchiveFiles(context.Background(), profile.Root{Path: filepath.Join(root, "chat-retired-"+in.Original.Selection.OperationID), ProfileID: in.Original.Profile.ProfileID, Device: old.Device, Inode: old.Inode, OwnerUID: old.OwnerUID, Mode: 0700})
	if err != nil {
		t.Fatal(err)
	}
	inventory := sha256.Sum256([]byte(seamJSON(t, files)))
	expected := seamJSON(t, preparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1", ObserverBuildID: BuildID, ProfileID: in.Original.Profile.ProfileID, Publication: publication, Acknowledgement: recoveryAcknowledgement(ack),
		LifecycleSHA: hex.EncodeToString(life.SnapshotDigest[:]), ArchiveDigest: hex.EncodeToString(inventory[:]), NewChatRoot: chatport.JournalRoot{Device: uint64(chat.Dev), Inode: chat.Ino, OwnerUID: chat.Uid}})
	if observed != expected {
		t.Fatalf("prepared observation bytes changed:\n got %s\nwant %s", observed, expected)
	}
}

func TestNativeSeamPreparedEmptyRefusalsAndLockOrder(t *testing.T) {
	cases := map[string]string{
		"access-digest":      "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"access-binding":     "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]",
		"missing-root":       "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_STORE_UNAVAILABLE)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_STORE_UNAVAILABLE)[*errors.joinError(COMPUTER_MUTATION_STORE_UNAVAILABLE)[*mutation.Failure(COMPUTER_MUTATION_STORE_UNAVAILABLE)]]]]]]",
		"expected-record":    "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_STORE_NOT_SETTLED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_STORE_NOT_SETTLED)[*errors.joinError(COMPUTER_MUTATION_STORE_NOT_SETTLED)[*mutation.Failure(COMPUTER_MUTATION_STORE_NOT_SETTLED)]]]]]]",
		"access-and-records": "*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*access.storeFailure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store))]]]]",
		"late-chat":          "*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*access.inspectionCallbackFailure(COMPUTER_ACCESS_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\nCOMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*authority.Failure(COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)); *errors.joinError(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*errors.joinError(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)[*mutation.Failure(COMPUTER_MUTATION_INSPECTION_CALLBACK_REFUSED)]]]]]]",
	}
	for _, kind := range []string{"access-digest", "access-binding", "missing-root", "expected-record", "access-and-records", "late-chat"} {
		t.Run(kind, func(t *testing.T) {
			in, _, _ := seamPreparedFixture(t)
			switch kind {
			case "access-digest":
				in.Original.AccessDigest[0]++
			case "access-binding":
				in.Original.ComputerID = "other-computer"
			case "missing-root":
				if err := os.RemoveAll(filepath.Join(in.Original.Profile.Root, "computer", "mutations")); err != nil {
					t.Fatal(err)
				}
			case "expected-record":
				seamTamperRecord(t, in)
			case "access-and-records":
				in.Original.AccessDigest[0]++
				seamTamperRecord(t, in)
			}
			visits := 0
			err := inspectPreparedEmptyRecovery(context.Background(), in, func(preparedEmptyInspection) error {
				visits++
				if kind == "late-chat" {
					if err := os.WriteFile(filepath.Join(in.Original.Profile.Root, "chat", "late-unknown"), []byte("retained"), 0600); err != nil {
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

// The prepared observation's output spelling, independent of its Go type.
func TestPreparedEmptyInspectionJSONGolden(t *testing.T) {
	root := chatport.JournalRoot{Device: 1, Inode: 4, OwnerUID: 501}
	value := preparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1", ObserverBuildID: "observer", ProfileID: "p1", Publication: chatport.HandoffPublication{Binding: chatport.HandoffBinding{ProfileID: "p1", BackendGeneration: "next", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: chatport.JournalRoot{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: root}, HandoffID: "handoff", ReceiptDigest: [32]byte{9}},
		Acknowledgement: recoveryAcknowledgement(wire.CoreRetirementAcknowledged{HandoffId: "handoff", ReceiptDigest: "09", AckDigest: "0a"}), LifecycleSHA: "0b", ArchiveDigest: "0c", NewChatRoot: root}
	want := `{"schema":"farol-prepared-empty-inspection/1","observerBuildId":"observer","profileId":"p1","publication":{"Binding":{"ProfileID":"p1","BackendGeneration":"next","BuildID":"build","HostLifetimeID":"host","ChildLaunchID":"child","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":4,"OwnerUID":501}},"HandoffID":"handoff","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"acknowledgement":{"handoffId":"handoff","receiptDigest":"09","ackDigest":"0a"},"lifecycleSHA":"0b","archiveInventoryDigest":"0c","newChatRoot":{"Device":1,"Inode":4,"OwnerUID":501}}`
	if raw, err := json.Marshal(value); err != nil || string(raw) != want {
		t.Fatalf("prepared observation spelling changed: %v\n got %s\nwant %s", err, raw, want)
	}
}

// inspect-prepared-empty-recovery serializes only after every claim closed: the
// exact observation and a newline with exit 0; a short or failed write exits 1
// with no diagnostic; a refusal exits 1 with its diagnostic and writes nothing.
// The caller's streams are never closed.
func TestNativePreparedEmptyCommandBytesAndDeliveryFailures(t *testing.T) {
	for _, mode := range []string{"exact", "short", "error", "refused"} {
		t.Run(mode, func(t *testing.T) {
			in, _, _ := seamPreparedFixture(t)
			var want string
			if mode != "refused" {
				if err := inspectPreparedEmptyRecovery(context.Background(), in, func(v preparedEmptyInspection) error { want = seamJSON(t, v) + "\n"; return nil }); err != nil {
					t.Fatal(err)
				}
			} else {
				seamTamperRecord(t, in)
			}
			binding := in.Original.Profile
			frame := in
			frame.Original.Profile = emptyRecoveryProfile{}
			raw, err := json.Marshal(frame)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"inspect-prepared-empty-recovery", "--profile", binding.ProfileID, "--profile-root", binding.Root, "--profile-device", strconv.FormatUint(binding.Device, 10), "--profile-inode", strconv.FormatUint(binding.Inode, 10), "--expected-build", BuildID}
			out := &emptyRecoveryFaultOutput{}
			if mode == "short" || mode == "error" {
				out.fault = mode
			}
			input := &emptyRecoveryClosingInput{Reader: bytes.NewReader(raw)}
			var diagnostics bytes.Buffer
			code := Run(args, input, out, &diagnostics)
			if out.closes != 0 || input.closes != 0 {
				t.Fatal("caller's streams closed")
			}
			switch mode {
			case "exact":
				if code != 0 || diagnostics.Len() != 0 || out.String() != want {
					t.Fatalf("= %d, %q\n got %q\nwant %q", code, diagnostics.String(), out.String(), want)
				}
			case "short":
				if code != 1 || diagnostics.Len() != 0 || out.String() != strings.TrimSuffix(want, "\n") {
					t.Fatal(code, diagnostics.String(), out.String())
				}
			case "error":
				if code != 1 || diagnostics.Len() != 0 || out.Len() != 0 || out.writes != 1 {
					t.Fatal(code, diagnostics.String(), out.String())
				}
			default:
				if code != 1 || diagnostics.String() != "PREPARED_EMPTY_INSPECTION_REFUSED\n" || out.writes != 0 {
					t.Fatal(code, diagnostics.String(), out.writes)
				}
			}
		})
	}
}
