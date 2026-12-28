package recovery

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestDecodeIsStrictAndCanonical(t *testing.T) {
	var value store.EmptyRecoveryInput
	if !decode([]byte(`{"OwnerID":"owner"}`), &value) || value.OwnerID != "owner" {
		t.Fatalf("canonical selection refused: %+v", value)
	}
	for _, raw := range []string{``, `{`, `{"ownerID":"owner"}`, `{"Other":1}`, `{"OwnerID":"a","OwnerID":"b"}`, `{} {}`, `[]`, `null`} {
		var v store.EmptyRecoveryInput
		if decode([]byte(raw), &v) {
			t.Errorf("decode(%s) accepted", raw)
		}
	}
	if !selected(store.EmptyRecoveryInput{}) || selected(store.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{Root: "/p"}}) {
		t.Fatal("a selection must leave its profile to the flags")
	}
}

type shortWriter struct{ n int }

func (w shortWriter) Write(p []byte) (int, error) { return min(w.n, len(p)), nil }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestLineWritesOneJSONLineOrFails(t *testing.T) {
	var out bytes.Buffer
	if err := line(&out, map[string]int{"a": 1}); err != nil || out.String() != "{\"a\":1}\n" {
		t.Fatalf("line = %q, %v", out.String(), err)
	}
	if err := line(shortWriter{3}, map[string]int{"a": 1}); err != io.ErrShortWrite {
		t.Fatal(err)
	}
	if err := line(failingWriter{}, map[string]int{"a": 1}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := line(&out, func() {}); err == nil {
		t.Fatal("unencodable value written")
	}
}

// digest is the JSON array encoding/json writes for a [32]byte.
func digest(d [32]byte) string {
	elements := make([]string, len(d))
	for i, b := range d {
		elements[i] = strconv.Itoa(int(b))
	}
	return "[" + strings.Join(elements, ",") + "]"
}

// malformedDigests are JSON arrays that are not exactly 32 bytes. Before the
// length check, encoding/json decoded the first four as d itself whenever its
// last byte is zero: excess elements are dropped, a missing one is zero and a
// null one is skipped.
func malformedDigests(d [32]byte) map[string]string {
	valid := strings.TrimSuffix(digest(d), "]")
	last := strings.LastIndex(valid, ",")
	return map[string]string{
		"excess 0":     valid + ",0]",
		"excess 255":   valid + ",255]",
		"truncated":    valid[:last] + "]",
		"null element": valid[:last] + ",null]",
		"256":          valid[:last] + ",256]",
		"negative":     valid[:last] + ",-1]",
	}
}

func TestMalformedDigestsAreNot32Bytes(t *testing.T) {
	for name, raw := range malformedDigests([32]byte{7}) {
		var elements []any
		if err := json.Unmarshal([]byte(raw), &elements); err != nil {
			t.Fatal(name, err)
		}
		if n := len(elements); name == "excess 0" || name == "excess 255" {
			if n != 33 {
				t.Fatal(name, n)
			}
		} else if name == "truncated" && n != 31 || name != "truncated" && n != 32 {
			t.Fatal(name, n)
		}
	}
}

// selectionDigests are the digest fields of an empty recovery selection.
var selectionDigests = []string{`{"AccessDigest":%s}`, `{"Selection":{"HeadDigest":%s}}`, `{"Selection":{"LifecycleDigest":%s}}`, `{"Interrupted":{"OriginalHandoffID":"h","ExpectedACKDigest":%s}}`}

// malformedSelections puts each malformed zero digest in each field template.
func malformedSelections(fields []string) map[string]string {
	selections := map[string]string{}
	for _, field := range fields {
		for name, malformed := range malformedDigests([32]byte{}) {
			raw := fmt.Sprintf(field, malformed)
			selections[name+" in "+raw] = raw
		}
	}
	return selections
}

// acknowledgementCases are host acknowledgement lines for prepared, each with
// the publication the host step returns and its error.
func acknowledgementCases(t *testing.T) map[string]struct {
	line string
	host handoff.Publication
	err  error
} {
	t.Helper()
	exact := ackLine(t, prepared)
	crossed := prepared
	crossed.HandoffID = "other"
	digestField := `"ReceiptDigest":` + digest(prepared.ReceiptDigest)
	if !strings.Contains(exact, digestField) || !strings.Contains(exact, `"HandoffID":"handoff",`) {
		t.Fatal("publication encoding changed")
	}
	unknown := handoff.Publication{}
	return map[string]struct {
		line string
		host handoff.Publication
		err  error
	}{
		"exact":         {exact, prepared, nil},
		"missing field": {strings.Replace(exact, `"HandoffID":"handoff",`, "", 1), unknown, handoff.Unknown},
		"short digest":  {strings.Replace(exact, digestField, `"ReceiptDigest":`+malformedDigests(prepared.ReceiptDigest)["truncated"], 1), unknown, handoff.Unknown},
		"unknown field": {strings.Replace(exact, `{"Publication"`, `{"Other":1,"Publication"`, 1), unknown, handoff.Unknown},
		"extra value":   {strings.TrimSuffix(exact, "\n") + " {}\n", unknown, handoff.Unknown},
		"over-length":   {`{"Publication":{"HandoffID":"` + strings.Repeat("x", 4096) + `"}}` + "\n", unknown, handoff.Unknown},
		"crossed":       {ackLine(t, crossed), crossed, nil},
	}
}

func TestAcknowledgeReadsOnlyAnExactCompleteLine(t *testing.T) {
	for name, c := range acknowledgementCases(t) {
		got, err := acknowledge(bufio.NewReader(strings.NewReader(c.line)))
		if got != c.host || err != c.err {
			t.Errorf("%s: acknowledge = %+v, %v", name, got, err)
		}
	}
	for name, raw := range map[string]string{"eof": "", "no newline": strings.TrimSuffix(ackLine(t, prepared), "\n"), "not json": "not json\n", "alias": strings.Replace(ackLine(t, prepared), `"Publication"`, `"publication"`, 1)} {
		if got, err := acknowledge(bufio.NewReader(strings.NewReader(raw))); got != (handoff.Publication{}) || err != handoff.Unknown {
			t.Errorf("%s: acknowledge = %+v, %v", name, got, err)
		}
	}
}

// One malformed acknowledgement set through both preparations: each keeps
// its own diagnostic and its own published line, and only the exact
// publication is acknowledged.
func TestBothPreparationsShareTheAcknowledgementOutcomes(t *testing.T) {
	for name, c := range acknowledgementCases(t) {
		wantCode, lines := 1, 1
		if name == "exact" {
			wantCode, lines = 0, 2
		}
		out := &stream{Buffer: &bytes.Buffer{}}
		code, diagnostics, host, err := run(t, "{}\n"+c.line, out, time.Now())
		wantDiagnostics := "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
		if wantCode == 0 {
			wantDiagnostics = ""
		}
		if code != wantCode || diagnostics != wantDiagnostics || host != c.host || err != c.err || strings.Count(out.String(), "\n") != lines || !strings.HasPrefix(out.String(), `{"schema":"farol-empty-recovery-prepared/1"`) {
			t.Errorf("empty %s: exit %d, %q, host %+v, %v, output %q", name, code, diagnostics, host, err, out.String())
		}
		out = &stream{Buffer: &bytes.Buffer{}}
		r := runPreserved(t, prepared, "{}\n"+c.line, out)
		wantDiagnostics = "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
		if wantCode == 0 {
			wantDiagnostics = ""
		}
		if r.code != wantCode || r.diagnostics != wantDiagnostics || r.host != c.host || r.hostErr != c.err || strings.Count(out.String(), "\n") != lines || !strings.HasPrefix(out.String(), `{"schema":"farol-preserved-recovery-prepared/1"`) {
			t.Errorf("preserved %s: %+v, output %q", name, r, out.String())
		}
	}
}

// requirePinned requires raw to be exactly the bytes of want, to be read back
// by decode as want, and to be refused with one field more.
func requirePinned[T any](t *testing.T, decode func([]byte, *T) bool, raw string, want T) {
	t.Helper()
	var got T
	if !decode([]byte(raw), &got) || !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded %+v\nwant %+v", got, want)
	}
	if encoded, err := json.Marshal(want); err != nil || string(encoded) != raw {
		t.Fatalf("changed bytes: %v\n got %s\nwant %s", err, encoded, raw)
	}
	var refused T
	if decode([]byte(`{"Other":1,`+raw[1:]), &refused) {
		t.Fatal("unknown field accepted")
	}
}

// The selections these commands read from stdin, every field set. Their names
// and order are input bytes, and those of the preserved one also the pending
// intent's and the observation's.
func TestStdinSelectionBytesArePinned(t *testing.T) {
	const empty = `{"Profile":{"ProfileID":"profile","Root":"/profile","Device":11,"Inode":12},"Selection":{"OperationID":"operation","Current":{"ProfileID":"b-profile","BackendGeneration":"b-backend","BuildID":"b-build","HostLifetimeID":"b-host","ChildLaunchID":"b-child","ParentRoot":{"Device":21,"Inode":22,"OwnerUID":23},"ChatRoot":{"Device":24,"Inode":25,"OwnerUID":26}},"HeadDigest":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,101],"LifecycleDigest":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,102],"Next":{"ProfileID":"n-profile","BackendGeneration":"n-backend"},"BuildID":"build","HostLifetimeID":"host","ChildLaunchID":"child"},"OwnerID":"owner","ComputerID":"computer","AccessDigest":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,103],"Mutations":[{"Key":"key","SHA256":"sha","Binding":{"Identity":{"OperationID":"m-operation","OwnerID":"m-owner","SessionID":"m-session","TaskID":"m-task","TaskEpoch":71,"ParticipantID":"m-participant","Scope":"m-scope","ProfileID":"m-profile","ComputerID":"m-computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":72,"RelativePath":"note.md","Connector":{"BuildID":"c-build","BackendGeneration":"c-backend","RuntimeID":"c-runtime","ConnectorGeneration":73,"SessionID":"c-session","TaskID":"c-task","ParticipantID":"c-participant","TurnID":"c-turn","CallID":"c-call","TaskEpoch":74,"Generation":75,"Operation":"c-operation"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"76","Inode":"77"},"ExpectedInventory":"inventory"}}}],"Interrupted":{"OriginalHandoffID":"original","ExpectedACKDigest":[4,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,104]},"UnacknowledgedDev":true,"InstalledEmpty":true,"InstalledPreserved":true,"Preserved":[{"Key":"p-key","SHA256":"p-sha","OutputParent":"parent","Identity":{"OperationID":"p-operation","OwnerID":"p-owner","SessionID":"p-session","TaskID":"p-task","TaskEpoch":71,"ParticipantID":"p-participant","Scope":"p-scope","ProfileID":"p-profile","ComputerID":"p-computer"}}],"ColdRestartBeforeBootSession":"boot"}`
	want := store.EmptyRecoveryInput{
		Profile: recovery.RecoveryProfile{ProfileID: "profile", Root: "/profile", Device: 11, Inode: 12},
		Selection: store.EmptyRecoverySelection{OperationID: "operation", Current: handoff.Binding{ProfileID: "b-profile", BackendGeneration: "b-backend", BuildID: "b-build", HostLifetimeID: "b-host", ChildLaunchID: "b-child", ParentRoot: journal.Root{Device: 21, Inode: 22, OwnerUID: 23}, ChatRoot: journal.Root{Device: 24, Inode: 25, OwnerUID: 26}},
			HeadDigest: [32]byte{0: 1, 31: 101}, LifecycleDigest: [32]byte{0: 2, 31: 102}, Next: journal.Scope{ProfileID: "n-profile", BackendGeneration: "n-backend"},
			BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child"},
		OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{0: 3, 31: 103},
		Mutations: []recovery.ComputerSettledRecord{recovery.ComputerSettledRecord{Key: "key", SHA256: "sha", Binding: recovery.ComputerMutationBinding{Identity: recovery.ComputerMutationIdentity{OperationID: "m-operation", OwnerID: "m-owner", SessionID: "m-session", TaskID: "m-task", TaskEpoch: 71, ParticipantID: "m-participant", Scope: "m-scope", ProfileID: "m-profile", ComputerID: "m-computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 72, RelativePath: "note.md",
			Connector: recovery.ComputerConnectorOrigin{BuildID: "c-build", BackendGeneration: "c-backend", RuntimeID: "c-runtime", ConnectorGeneration: 73, SessionID: "c-session", TaskID: "c-task", ParticipantID: "c-participant", TurnID: "c-turn", CallID: "c-call", TaskEpoch: 74, Generation: 75, Operation: "c-operation"},
			Scratch:   recovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: recovery.ComputerDirectoryIdentity{Device: "76", Inode: "77"}, ExpectedInventory: "inventory"}}}},
		Interrupted:       &store.InterruptedRecovery{OriginalHandoffID: "original", ExpectedACKDigest: [32]byte{0: 4, 31: 104}},
		UnacknowledgedDev: true, InstalledEmpty: true, InstalledPreserved: true,
		Preserved:                    []recovery.ComputerPreservedRecord{{Key: "p-key", SHA256: "p-sha", OutputParent: "parent", Identity: recovery.ComputerMutationIdentity{OperationID: "p-operation", OwnerID: "p-owner", SessionID: "p-session", TaskID: "p-task", TaskEpoch: 71, ParticipantID: "p-participant", Scope: "p-scope", ProfileID: "p-profile", ComputerID: "p-computer"}}},
		ColdRestartBeforeBootSession: "boot",
	}
	requirePinned(t, decode[store.EmptyRecoveryInput], empty, want)
	requirePinned(t, decode[store.PreparedEmptyInput], `{"Original":{"Profile":{"ProfileID":"profile","Root":"/profile","Device":11,"Inode":12},"Selection":{"OperationID":"operation","Current":{"ProfileID":"b-profile","BackendGeneration":"b-backend","BuildID":"b-build","HostLifetimeID":"b-host","ChildLaunchID":"b-child","ParentRoot":{"Device":21,"Inode":22,"OwnerUID":23},"ChatRoot":{"Device":24,"Inode":25,"OwnerUID":26}},"HeadDigest":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,101],"LifecycleDigest":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,102],"Next":{"ProfileID":"n-profile","BackendGeneration":"n-backend"},"BuildID":"build","HostLifetimeID":"host","ChildLaunchID":"child"},"OwnerID":"owner","ComputerID":"computer","AccessDigest":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,103],"Mutations":[{"Key":"key","SHA256":"sha","Binding":{"Identity":{"OperationID":"m-operation","OwnerID":"m-owner","SessionID":"m-session","TaskID":"m-task","TaskEpoch":71,"ParticipantID":"m-participant","Scope":"m-scope","ProfileID":"m-profile","ComputerID":"m-computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":72,"RelativePath":"note.md","Connector":{"BuildID":"c-build","BackendGeneration":"c-backend","RuntimeID":"c-runtime","ConnectorGeneration":73,"SessionID":"c-session","TaskID":"c-task","ParticipantID":"c-participant","TurnID":"c-turn","CallID":"c-call","TaskEpoch":74,"Generation":75,"Operation":"c-operation"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"76","Inode":"77"},"ExpectedInventory":"inventory"}}}],"Interrupted":{"OriginalHandoffID":"original","ExpectedACKDigest":[4,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,104]},"UnacknowledgedDev":true,"InstalledEmpty":true,"InstalledPreserved":true,"Preserved":[{"Key":"p-key","SHA256":"p-sha","OutputParent":"parent","Identity":{"OperationID":"p-operation","OwnerID":"p-owner","SessionID":"p-session","TaskID":"p-task","TaskEpoch":71,"ParticipantID":"p-participant","Scope":"p-scope","ProfileID":"p-profile","ComputerID":"p-computer"}}],"ColdRestartBeforeBootSession":"boot"},"PendingSHA":[5,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,105],"OriginalSteps":6}`,
		store.PreparedEmptyInput{Original: want, PendingSHA: [32]byte{0: 5, 31: 105}, OriginalSteps: 6})
	requirePinned(t, decode[store.PreservedRecoveryInput], `{"Profile":{"ProfileID":"profile","Root":"/profile","Device":11,"Inode":12},"Selection":{"OperationID":"operation","Current":{"Scope":{"ProfileID":"s-profile","BackendGeneration":"s-backend"},"ParentRoot":{"Device":31,"Inode":32,"OwnerUID":33},"ChatRoot":{"Device":34,"Inode":35,"OwnerUID":36}},"Next":{"ProfileID":"n-profile","BackendGeneration":"n-backend"},"BuildID":"build","HostLifetimeID":"host","ChildLaunchID":"child","HandoffDigest":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,101],"LifecycleDigest":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,102],"ResultsDigest":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,103]},"OwnerID":"owner","ComputerID":"computer","AccessDigest":[4,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,104],"Mutations":[{"Key":"key","SHA256":"sha","Binding":{"Identity":{"OperationID":"m-operation","OwnerID":"m-owner","SessionID":"m-session","TaskID":"m-task","TaskEpoch":71,"ParticipantID":"m-participant","Scope":"m-scope","ProfileID":"m-profile","ComputerID":"m-computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":72,"RelativePath":"note.md","Connector":{"BuildID":"c-build","BackendGeneration":"c-backend","RuntimeID":"c-runtime","ConnectorGeneration":73,"SessionID":"c-session","TaskID":"c-task","ParticipantID":"c-participant","TurnID":"c-turn","CallID":"c-call","TaskEpoch":74,"Generation":75,"Operation":"c-operation"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"76","Inode":"77"},"ExpectedInventory":"inventory"}}}]}`, store.PreservedRecoveryInput{
		Profile: recovery.RecoveryProfile{ProfileID: "profile", Root: "/profile", Device: 11, Inode: 12},
		Selection: store.PreservedRecoverySelection{OperationID: "operation",
			Current: store.PreservedRecoveryBinding{Scope: journal.Scope{ProfileID: "s-profile", BackendGeneration: "s-backend"}, ParentRoot: journal.Root{Device: 31, Inode: 32, OwnerUID: 33}, ChatRoot: journal.Root{Device: 34, Inode: 35, OwnerUID: 36}},
			Next:    journal.Scope{ProfileID: "n-profile", BackendGeneration: "n-backend"}, BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child",
			HandoffDigest: [32]byte{0: 1, 31: 101}, LifecycleDigest: [32]byte{0: 2, 31: 102}, ResultsDigest: [32]byte{0: 3, 31: 103}},
		OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{0: 4, 31: 104},
		Mutations: []recovery.ComputerOwnerRecord{recovery.ComputerOwnerRecord{Key: "key", SHA256: "sha", Binding: recovery.ComputerMutationBinding{Identity: recovery.ComputerMutationIdentity{OperationID: "m-operation", OwnerID: "m-owner", SessionID: "m-session", TaskID: "m-task", TaskEpoch: 71, ParticipantID: "m-participant", Scope: "m-scope", ProfileID: "m-profile", ComputerID: "m-computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 72, RelativePath: "note.md",
			Connector: recovery.ComputerConnectorOrigin{BuildID: "c-build", BackendGeneration: "c-backend", RuntimeID: "c-runtime", ConnectorGeneration: 73, SessionID: "c-session", TaskID: "c-task", ParticipantID: "c-participant", TurnID: "c-turn", CallID: "c-call", TaskEpoch: 74, Generation: 75, Operation: "c-operation"},
			Scratch:   recovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: recovery.ComputerDirectoryIdentity{Device: "76", Inode: "77"}, ExpectedInventory: "inventory"}}}},
	})
}
