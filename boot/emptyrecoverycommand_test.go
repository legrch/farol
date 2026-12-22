package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/boot/container"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/app/services/handoff"
	"github.com/legrch/farol/modules/chat/app/services/recovery"
	recoverycommand "github.com/legrch/farol/modules/chat/command/recovery"
	domainhandoff "github.com/legrch/farol/modules/chat/domain/handoff"
	domainrecovery "github.com/legrch/farol/modules/chat/domain/recovery"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	"github.com/legrch/farol/pkg/ipc"
)

// Test-only renames of the helpers that moved to their owners, so the
// existing tests read unchanged.
var emptyRecoveryCanonicalFields = ipc.CanonicalFields

type (
	emptyRecoveryRecordValidator = handoff.RecordValidator
	emptyRecoveryFile            = recoverynative.File
	emptyRecoveryInspectionInput = store.EmptyRecoveryInput
	emptyRecoveryProfile         = domainrecovery.RecoveryProfile
	interruptedRetirementInput   = store.InterruptedRecovery
	emptyRecoveryInspection      = store.EmptyRecoveryInspection
)

// chatRecovery is the recovery role as boot registers it. The native tests here
// reach the serve runtime's unexported owners, so they stay in this package.
func chatRecovery() recoverycommand.Dependencies { return container.ChatRecovery(BuildID) }

// The family's entry points now live in the Chat recovery adapter and service,
// composed exactly as boot registers them. These test-only shims keep the
// existing tests' calls; each adds nothing but the composition.
func runEmptyRecoveryPreparation(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunPrepare(chatRecovery(), args, in, out, diagnostics, false)
}

func runInstalledEmptyRecoveryPreparation(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunPrepare(chatRecovery(), args, in, out, diagnostics, true)
}

// The removed private deadline seam is the adapter's clock: the deadline
// starts at entry, Timeout after Now.
func runEmptyRecoveryPreparationDeadline(args []string, in io.Reader, out, diagnostics io.Writer, deadline time.Time) int {
	d := chatRecovery()
	d.Now = func() time.Time { return deadline.Add(-recoverycommand.Timeout) }
	return recoverycommand.RunPrepare(d, args, in, out, diagnostics, false)
}

func runPreparedEmptyInspection(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunInspectPrepared(chatRecovery(), args, in, out, diagnostics)
}

func inspectEmptyRecovery(ctx context.Context, in emptyRecoveryInspectionInput, visit func(emptyRecoveryInspection) error) error {
	_, err := chatRecovery().Inspect(ctx, recovery.InspectCommand{Input: in, Visit: visit})
	return err
}

// The host callback acknowledges the publication it was given; a nil callback
// stays nil.
func prepareEmptyRecovery(ctx context.Context, in emptyRecoveryInspectionInput, hostACK func(domainhandoff.Publication) error) (wire.CoreRetirementAcknowledged, error) {
	cmd := recovery.PrepareCommand{Input: in}
	if hostACK != nil {
		cmd.Host = func(p domainhandoff.Publication) (domainhandoff.Publication, error) { return p, hostACK(p) }
	}
	result, err := chatRecovery().Prepare(ctx, cmd)
	if err != nil {
		return wire.CoreRetirementAcknowledged{}, err
	}
	a := result.Acknowledgement
	return wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest}, nil
}

func TestEmptyRecoveryCommandRejectsCaseAliasesRecursively(t *testing.T) {
	for _, raw := range []string{
		`{"OwnerID":"wrong","ownerid":"selected"}`,
		`{"Selection":{"Current":{"ProfileID":"wrong","profileid":"selected"}}}`,
		`{"Mutations":[{"Binding":{"Identity":{"OwnerID":"wrong","ownerID":"selected"}}}]}`,
		`{"Selection":{"Next":{"backendGeneration":"selected"}}}`,
	} {
		if emptyRecoveryCanonicalFields([]byte(raw), reflect.TypeFor[emptyRecoveryInspectionInput]()) {
			t.Fatal("noncanonical destination spelling accepted", raw)
		}
	}
	if !emptyRecoveryCanonicalFields([]byte(`{"OwnerID":"selected","Selection":{"Current":{"ProfileID":"selected"}},"Mutations":[{"Binding":{"Identity":{"OwnerID":"selected"}}}]}`), reflect.TypeFor[emptyRecoveryInspectionInput]()) {
		t.Fatal("canonical nested selection refused")
	}
}

type inspectionCommandCloser struct{ *bytes.Buffer }

func (inspectionCommandCloser) Close() error { return nil }

// Seam characterization (ADR-0003 C0): the selected Computer inputs are part of
// the pending-intent bytes and command stdin, and the Computer observations are
// visitor values. Their JSON field names, order and shapes are pinned exactly,
// and each input type still accepts only its canonical field spellings.
func TestSeamRecoveryJSONGolden(t *testing.T) {
	identity := domainrecovery.ComputerMutationIdentity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	binding := domainrecovery.ComputerMutationBinding{Identity: identity, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: domainrecovery.ComputerConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "connector-session", TaskID: "connector-task", ParticipantID: "connector-participant", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: "write"},
		Scratch:   domainrecovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: domainrecovery.ComputerDirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
	const bindingJSON = `{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}`
	const identityJSON = `{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}`
	digest := [32]byte{1, 2, 3}
	const digestJSON = `[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`
	inputs := []struct {
		name   string
		value  any
		target reflect.Type
		want   string
	}{
		{"empty-settled", emptyRecoveryInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []domainrecovery.ComputerSettledRecord{{Key: "settled", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[emptyRecoveryInspectionInput](),
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"owner","ComputerID":"computer","AccessDigest":` + digestJSON + `,"Mutations":[{"Key":"settled","SHA256":"sha","Binding":` + bindingJSON + `}]}`},
		{"empty-preserved", emptyRecoveryInspectionInput{InstalledPreserved: true, Preserved: []domainrecovery.ComputerPreservedRecord{{Key: "chunk", SHA256: "sha", OutputParent: "parent", Identity: identity}, {Key: "result", SHA256: "sha", Identity: identity}}}, reflect.TypeFor[emptyRecoveryInspectionInput](),
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"","ComputerID":"","AccessDigest":` + zeroDigestJSON + `,"Mutations":null,"InstalledPreserved":true,"Preserved":[{"Key":"chunk","SHA256":"sha","OutputParent":"parent","Identity":` + identityJSON + `},{"Key":"result","SHA256":"sha","Identity":` + identityJSON + `}]}`},
		{"preserved-owner", preservedProfileInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []domainrecovery.ComputerOwnerRecord{{Key: "owner", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[preservedProfileInspectionInput](), `{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"Scope":{"ProfileID":"","BackendGeneration":""},"ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":"","HandoffDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"LifecycleDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"ResultsDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"OwnerID":"owner","ComputerID":"computer","AccessDigest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Mutations":[{"Key":"owner","SHA256":"sha","Binding":{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}}]}`},
		{"terminated-settled", terminatedProfileInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []domainrecovery.ComputerSettledRecord{{Key: "settled", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[terminatedProfileInspectionInput](), `{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Publication":{"Binding":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HandoffID":"","ReceiptDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"KnownACKDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"OwnerID":"owner","ComputerID":"computer","AccessDigest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Mutations":[{"Key":"settled","SHA256":"sha","Binding":{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}}]}`},
	}
	for _, input := range inputs {
		raw, err := json.Marshal(input.value)
		if err != nil || string(raw) != input.want {
			t.Fatalf("%s input bytes changed: %v\n got %s\nwant %s", input.name, err, raw, input.want)
		}
		if !emptyRecoveryCanonicalFields(raw, input.target) || bytes.Contains(raw, []byte(`"RelativePath"`)) && emptyRecoveryCanonicalFields(bytes.Replace(raw, []byte(`"RelativePath"`), []byte(`"relativePath"`), 1), input.target) {
			t.Fatalf("%s canonical field spellings changed", input.name)
		}
		decoded := reflect.New(input.target)
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(decoded.Interface()); err != nil {
			t.Fatalf("%s input no longer decodes: %v", input.name, err)
		}
		if again, err := json.Marshal(decoded.Elem().Interface()); err != nil || !bytes.Equal(again, raw) {
			t.Fatalf("%s input round trip changed: %s", input.name, again)
		}
	}
	root := domainrecovery.ComputerRoot{Path: "/profile/computer", Device: 11, Inode: 12, OwnerUID: 501}
	retained := domainrecovery.ComputerRetainedRecord{Key: "settled", SHA256: "sha", Identity: identity}
	owner := domainrecovery.ComputerRetainedRecord{Key: "owner", SHA256: "sha", Identity: identity}
	access := domainrecovery.ComputerAccessInspection{Binding: domainrecovery.ComputerAccessBinding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, Digest: digest, Status: domainrecovery.ComputerAccessStatus{Revision: 2, Generation: 3, ApprovalPresent: true}}
	empty := emptyRecoveryInspection{Access: access,
		Retained:            domainrecovery.ComputerSettledInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]domainrecovery.ComputerRetainedRecord{retained, retained}},
		InterruptedRetained: &domainrecovery.ComputerInterruptedInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [5]domainrecovery.ComputerRetainedRecord{retained}},
		EmptyRetained:       &domainrecovery.ComputerEmptyInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16},
		PreservedRetained:   &domainrecovery.ComputerPreservedInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: []domainrecovery.ComputerRetainedRecord{retained}, ReservedProcesses: 1}}
	terminated := terminatedProfileInspection{Access: access, Retained: empty.Retained}
	preserved := preservedProfileInspection{Access: access, Mutations: &domainrecovery.ComputerOwnerInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: []domainrecovery.ComputerRetainedRecord{owner}}, EmptyMutations: empty.EmptyRetained}
	observations := []struct {
		name  string
		value any
		want  string
	}{
		{"access", empty.Access, `{"Binding":{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},"Digest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Status":{"Revision":2,"Generation":3,"ApprovalPresent":true}}`},
		{"settled", empty.Retained, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16,"Retained":[{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}},{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}}]}`},
		{"interrupted", empty.InterruptedRetained, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16,"Retained":[{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}},{"Key":"","SHA256":"","Identity":{"OperationID":"","OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","Scope":"","ProfileID":"","ComputerID":""}},{"Key":"","SHA256":"","Identity":{"OperationID":"","OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","Scope":"","ProfileID":"","ComputerID":""}},{"Key":"","SHA256":"","Identity":{"OperationID":"","OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","Scope":"","ProfileID":"","ComputerID":""}},{"Key":"","SHA256":"","Identity":{"OperationID":"","OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","Scope":"","ProfileID":"","ComputerID":""}}]}`},
		{"empty", empty.EmptyRetained, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16}`},
		{"preserved", empty.PreservedRetained, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16,"Retained":[{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}}],"ReservedProcesses":1}`},
		{"terminated-access", terminated.Access, `{"Binding":{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},"Digest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Status":{"Revision":2,"Generation":3,"ApprovalPresent":true}}`},
		{"terminated-settled", terminated.Retained, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16,"Retained":[{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}},{"Key":"settled","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}}]}`},
		{"owner", preserved.Mutations, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16,"Retained":[{"Key":"owner","SHA256":"sha","Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}}]}`},
		{"owner-empty", preserved.EmptyMutations, `{"Root":{"Path":"/profile/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16}`},
		{"owner-access", preserved.Access, `{"Binding":{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},"Digest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Status":{"Revision":2,"Generation":3,"ApprovalPresent":true}}`},
	}
	for _, observation := range observations {
		raw, err := json.Marshal(observation.value)
		if err != nil || string(raw) != observation.want {
			t.Fatalf("%s observation bytes changed: %v\n got %s\nwant %s", observation.name, err, raw, observation.want)
		}
	}
}

const zeroDigestJSON = `[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`

type emptyRecoveryClosingInput struct {
	io.Reader
	closes int
}

func (s *emptyRecoveryClosingInput) Close() error { s.closes++; return nil }

// The remaining persisted spellings: every optional selection field (pending
// intent and stdin bytes) and the preserved-file inventory entry, whose JSON is
// hashed into the prepared observation's archiveInventoryDigest.
func TestSeamRecoveryOptionalJSONGolden(t *testing.T) {
	in := emptyRecoveryInspectionInput{Interrupted: &interruptedRetirementInput{OriginalHandoffID: "handoff", ExpectedACKDigest: [32]byte{4}}, UnacknowledgedDev: true, InstalledEmpty: true, ColdRestartBeforeBootSession: "boot-session"}
	want := `{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"","ComputerID":"","AccessDigest":` + zeroDigestJSON + `,"Mutations":null,"Interrupted":{"OriginalHandoffID":"handoff","ExpectedACKDigest":[4,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"UnacknowledgedDev":true,"InstalledEmpty":true,"ColdRestartBeforeBootSession":"boot-session"}`
	if raw, err := json.Marshal(in); err != nil || string(raw) != want {
		t.Fatalf("optional selection bytes changed: %v\n got %s\nwant %s", err, raw, want)
	}
	files := map[string]emptyRecoveryFile{"chat-results": {Device: 1, Inode: 2, Mode: 040700, OwnerUID: 501}, "chat-lifecycle.json": {Device: 1, Inode: 3, Mode: 0100600, OwnerUID: 501, SHA256: [32]byte{5}}}
	want = `{"chat-lifecycle.json":{"Device":1,"Inode":3,"Mode":33152,"OwnerUID":501,"SHA256":[5,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"chat-results":{"Device":1,"Inode":2,"Mode":16832,"OwnerUID":501,"SHA256":` + zeroDigestJSON + `}}`
	if raw, err := json.Marshal(files); err != nil || string(raw) != want {
		t.Fatalf("inventory bytes changed: %v\n got %s\nwant %s", err, raw, want)
	}
}

// malformedDigestVariants name the JSON arrays for a [32]byte that are not
// exactly 32 integers from 0 to 255. encoding/json alone decodes the excess
// variants as the digest itself, and the truncated and null ones too whenever
// the digest's last byte is zero.
var malformedDigestVariants = []string{"excess-0", "excess-255", "truncated", "null-element", "256", "negative"}

// withMalformedDigest rewrites the one JSON array of d after "key": in raw as
// the named malformed variant.
func withMalformedDigest(t *testing.T, raw, key string, d [32]byte, variant string) string {
	t.Helper()
	elements := make([]string, len(d))
	for i, b := range d {
		elements[i] = strconv.Itoa(int(b))
	}
	changed := append([]string(nil), elements...)
	switch variant {
	case "excess-0":
		changed = append(changed, "0")
	case "excess-255":
		changed = append(changed, "255")
	case "truncated":
		changed = changed[:len(changed)-1]
	case "null-element":
		changed[len(changed)-1] = "null"
	case "256":
		changed[len(changed)-1] = "256"
	case "negative":
		changed[len(changed)-1] = "-1"
	default:
		t.Fatal("unknown digest variant", variant)
	}
	exact := `"` + key + `":[` + strings.Join(elements, ",") + "]"
	if strings.Count(raw, exact) != 1 {
		t.Fatalf("%s is not one exact digest in %s", key, raw)
	}
	return strings.Replace(raw, exact, `"`+key+`":[`+strings.Join(changed, ",")+"]", 1)
}

// malformedOwners name host ACKs whose parent or Chat root omits OwnerUID or
// gives it as null; encoding/json decodes either as uid 0.
var malformedOwners = []string{"owner-omitted-parent", "owner-null-parent", "owner-omitted-chat", "owner-null-chat"}

// withMalformedOwner rewrites the OwnerUID of the named root's identity in an
// exact ACK line for p.
func withMalformedOwner(t *testing.T, raw string, p domainhandoff.Publication, variant string) string {
	t.Helper()
	key, identity := "ParentRoot", p.Binding.ParentRoot
	if strings.HasSuffix(variant, "-chat") {
		key, identity = "ChatRoot", p.Binding.ChatRoot
	}
	exact := fmt.Sprintf(`"%s":{"Device":%d,"Inode":%d,"OwnerUID":%d}`, key, identity.Device, identity.Inode, identity.OwnerUID)
	changed := fmt.Sprintf(`"%s":{"Device":%d,"Inode":%d}`, key, identity.Device, identity.Inode)
	if strings.Contains(variant, "-null-") {
		changed = fmt.Sprintf(`"%s":{"Device":%d,"Inode":%d,"OwnerUID":null}`, key, identity.Device, identity.Inode)
	}
	if strings.Count(raw, exact) != 1 {
		t.Fatalf("%s is not one exact identity in %s", key, raw)
	}
	return strings.Replace(raw, exact, changed, 1)
}
