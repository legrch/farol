package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	domain "github.com/legrch/farol/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
)

func TestEmptyRecoveryCommandInvalidSelectionRefusesBeforeNativeIO(t *testing.T) {
	args := []string{"--profile", "synthetic", "--profile-root", "/private/tmp/never-created-by-this-command", "--profile-device", "1", "--profile-inode", "2", "--expected-build", BuildID}
	for _, raw := range []string{"", `{`, `{"unknown":true}`, `{"Profile":{"ProfileID":"other"}}`, `{"OwnerID":"one","OwnerID":"two"}`, `{} {}`, string(bytes.Repeat([]byte(" "), 65537))} {
		var out, diagnostics bytes.Buffer
		if code := runEmptyRecoveryInspection(args, bytes.NewBufferString(raw), &out, &diagnostics); code != 2 || out.Len() != 0 {
			t.Fatal("malformed input reached native observation", code)
		}
	}
	var out, diagnostics bytes.Buffer
	if code := Run([]string{"inspect-empty-recovery"}, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&out}, &diagnostics); code != 2 || out.Len() != 0 {
		t.Fatal(code)
	}
	if err := inspectEmptyRecovery(context.Background(), emptyRecoveryInspectionInput{}, func(emptyRecoveryInspection) error { t.Fatal("invalid source binding reached observer"); return nil }); err == nil {
		t.Fatal("invalid selection accepted")
	}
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
	identity := domain.Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	binding := domain.Binding{Identity: identity, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: domain.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "connector-session", TaskID: "connector-task", ParticipantID: "connector-participant", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: domain.WriteKind},
		Scratch:   domain.ScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: domain.DirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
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
		{"empty-settled", emptyRecoveryInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []mutationrepo.ExpectedSettledRecord{{Key: "settled", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[emptyRecoveryInspectionInput](),
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"owner","ComputerID":"computer","AccessDigest":` + digestJSON + `,"Mutations":[{"Key":"settled","SHA256":"sha","Binding":` + bindingJSON + `}]}`},
		{"empty-preserved", emptyRecoveryInspectionInput{InstalledPreserved: true, Preserved: []mutationrepo.ExpectedPreservedRecord{{Key: "chunk", SHA256: "sha", OutputParent: "parent", Identity: identity}, {Key: "result", SHA256: "sha", Identity: identity}}}, reflect.TypeFor[emptyRecoveryInspectionInput](),
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"","ComputerID":"","AccessDigest":` + zeroDigestJSON + `,"Mutations":null,"InstalledPreserved":true,"Preserved":[{"Key":"chunk","SHA256":"sha","OutputParent":"parent","Identity":` + identityJSON + `},{"Key":"result","SHA256":"sha","Identity":` + identityJSON + `}]}`},
		{"preserved-owner", preservedProfileInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []mutationrepo.ExpectedOwnerRecord{{Key: "owner", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[preservedProfileInspectionInput](), `{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"Scope":{"ProfileID":"","BackendGeneration":""},"ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":"","HandoffDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"LifecycleDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"ResultsDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"OwnerID":"owner","ComputerID":"computer","AccessDigest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Mutations":[{"Key":"owner","SHA256":"sha","Binding":{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}}]}`},
		{"terminated-settled", terminatedProfileInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []mutationrepo.ExpectedSettledRecord{{Key: "settled", SHA256: "sha", Binding: binding}}}, reflect.TypeFor[terminatedProfileInspectionInput](), `{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Publication":{"Binding":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HandoffID":"","ReceiptDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"KnownACKDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"OwnerID":"owner","ComputerID":"computer","AccessDigest":[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Mutations":[{"Key":"settled","SHA256":"sha","Binding":{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}}]}`},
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
	root := mutationrepo.Root{Path: "/profile/computer", Device: 11, Inode: 12, OwnerUID: 501}
	retained := mutationrepo.SettledRetainedRecord{Key: "settled", SHA256: "sha", Identity: identity}
	owner := mutationrepo.OwnerRetainedRecord{Key: "owner", SHA256: "sha", Identity: identity}
	access := accessrepo.ClosedInspection{Binding: accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, Digest: digest, Status: accessrepo.Status{Revision: 2, Generation: 3, ApprovalPresent: true}}
	empty := emptyRecoveryInspection{Access: access,
		Retained:            mutationrepo.SettledInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]mutationrepo.SettledRetainedRecord{retained, retained}},
		InterruptedRetained: &mutationrepo.InterruptedChatSettledInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [5]mutationrepo.SettledRetainedRecord{retained}},
		EmptyRetained:       &mutationrepo.EmptyInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16},
		PreservedRetained:   &mutationrepo.PreservedInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: []mutationrepo.SettledRetainedRecord{retained}, ReservedProcesses: 1}}
	terminated := terminatedProfileInspection{Access: access, Retained: empty.Retained}
	preserved := preservedProfileInspection{Access: access, Mutations: &mutationrepo.OwnerInspection{Root: root, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: []mutationrepo.OwnerRetainedRecord{owner}}, EmptyMutations: empty.EmptyRetained}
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
