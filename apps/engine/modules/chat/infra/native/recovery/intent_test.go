package recovery

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestPendingMatchesOnlyTheExactCanonicalIntent(t *testing.T) {
	original := store.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2}, OwnerID: "owner", Interrupted: &store.InterruptedRecovery{OriginalHandoffID: "h"}}
	raw, err := EncodeIntent(original)
	if err != nil {
		t.Fatal(err)
	}
	in := store.PreparedEmptyInput{Original: original, PendingSHA: sha256.Sum256(raw)}
	if !PendingMatches(raw, in) {
		t.Fatal("exact intent refused")
	}
	for name, changed := range map[string][]byte{
		"alias":     bytes.Replace(raw, []byte(`"OwnerID"`), []byte(`"ownerID"`), 1),
		"spaced":    bytes.Replace(raw, []byte(`,`), []byte(`, `), 1),
		"trailing":  append(append([]byte(nil), raw...), []byte(" {}")...),
		"unknown":   bytes.Replace(raw, []byte(`{"Profile"`), []byte(`{"Other":1,"Profile"`), 1),
		"other":     bytes.Replace(raw, []byte(`"owner"`), []byte(`"other"`), 1),
		"too short": []byte("{"),
	} {
		selected := in
		selected.PendingSHA = sha256.Sum256(changed)
		if PendingMatches(changed, selected) {
			t.Errorf("%s: accepted", name)
		}
	}
	other := in
	other.PendingSHA[0]++
	if PendingMatches(raw, other) {
		t.Fatal("another digest accepted")
	}
}

// Every spelling of a stored selection: absent optional fields are omitted, an
// absent mutation list is null, and each literal reads back as the value.
func TestIntentBytesAreStable(t *testing.T) {
	identity := recovery.ComputerMutationIdentity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	binding := recovery.ComputerMutationBinding{Identity: identity, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: recovery.ComputerConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "connector-session", TaskID: "connector-task", ParticipantID: "connector-participant", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: "write"},
		Scratch:   recovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: recovery.ComputerDirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
	const bindingJSON = `{"Identity":{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":3,"RelativePath":"note.md","Connector":{"BuildID":"build","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":4,"SessionID":"connector-session","TaskID":"connector-task","ParticipantID":"connector-participant","TurnID":"turn","CallID":"call","TaskEpoch":5,"Generation":6,"Operation":"write"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"8","Inode":"9"},"ExpectedInventory":"inventory"}}`
	const identityJSON = `{"OperationID":"operation","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","Scope":"external-connector","ProfileID":"profile","ComputerID":"computer"}`
	const digestJSON = `[1,2,3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`
	const zeroDigestJSON = `[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`
	digest := [32]byte{1, 2, 3}
	for _, input := range []struct {
		name  string
		value store.EmptyRecoveryInput
		want  string
	}{
		{"empty-settled", store.EmptyRecoveryInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: digest, Mutations: []recovery.ComputerSettledRecord{{Key: "settled", SHA256: "sha", Binding: binding}}},
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"owner","ComputerID":"computer","AccessDigest":` + digestJSON + `,"Mutations":[{"Key":"settled","SHA256":"sha","Binding":` + bindingJSON + `}]}`},
		{"empty-preserved", store.EmptyRecoveryInput{InstalledPreserved: true, Preserved: []recovery.ComputerPreservedRecord{{Key: "chunk", SHA256: "sha", OutputParent: "parent", Identity: identity}, {Key: "result", SHA256: "sha", Identity: identity}}},
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"","ComputerID":"","AccessDigest":` + zeroDigestJSON + `,"Mutations":null,"InstalledPreserved":true,"Preserved":[{"Key":"chunk","SHA256":"sha","OutputParent":"parent","Identity":` + identityJSON + `},{"Key":"result","SHA256":"sha","Identity":` + identityJSON + `}]}`},
		{"optional", store.EmptyRecoveryInput{Interrupted: &store.InterruptedRecovery{OriginalHandoffID: "handoff", ExpectedACKDigest: [32]byte{4}}, UnacknowledgedDev: true, InstalledEmpty: true, ColdRestartBeforeBootSession: "boot-session"},
			`{"Profile":{"ProfileID":"","Root":"","Device":0,"Inode":0},"Selection":{"OperationID":"","Current":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HeadDigest":` + zeroDigestJSON + `,"LifecycleDigest":` + zeroDigestJSON + `,"Next":{"ProfileID":"","BackendGeneration":""},"BuildID":"","HostLifetimeID":"","ChildLaunchID":""},"OwnerID":"","ComputerID":"","AccessDigest":` + zeroDigestJSON + `,"Mutations":null,"Interrupted":{"OriginalHandoffID":"handoff","ExpectedACKDigest":[4,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"UnacknowledgedDev":true,"InstalledEmpty":true,"ColdRestartBeforeBootSession":"boot-session"}`},
	} {
		raw, err := EncodeIntent(input.value)
		if err != nil || string(raw) != input.want {
			t.Errorf("%s bytes changed: %v\n got %s\nwant %s", input.name, err, raw, input.want)
		}
		if !PendingMatches([]byte(input.want), store.PreparedEmptyInput{Original: input.value, PendingSHA: sha256.Sum256([]byte(input.want))}) {
			t.Errorf("%s: the stored intent no longer matches its selection", input.name)
		}
	}
}
