package task

// These canonical storage/owner tests use the existing memory storage seam.
// They do not qualify native durability or upgrade/rollback on a Mac profile.
import (
	"bytes"
	"encoding/json"
	"errors"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type preExactIntent struct {
	Admission                   task.AdmissionBinding `json:",omitzero"`
	OperationID, TaskID, Digest string
	Action                      task.Action
	Binding                     task.Binding
	Parent                      task.Parent
	Expected                    task.Reference
}

func TestExactGuardPreservesLegacyCanonicalImageAndReader(t *testing.T) {
	j, m := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	image, err := filesystemDecode(m.data)
	if err != nil {
		t.Fatal(err)
	}
	type oldOperation struct {
		Reservation task.NativeReservation `json:",omitzero"`
		Events      task.EventLog          `json:",omitzero"`
		Intent      preExactIntent
		Lineage     task.Reference
		Receipt     task.Receipt
		Settled     bool
	}
	type oldImage struct {
		ProfileID  string
		Version    uint8
		Revision   uint64
		Tasks      map[string]repo.Snapshot
		Operations map[string]oldOperation
	}
	old := oldImage{image.ProfileID, image.Version, image.Revision, image.Tasks, map[string]oldOperation{}}
	for id, op := range image.Operations {
		i := op.Intent
		old.Operations[id] = oldOperation{op.Reservation, op.Events, preExactIntent{i.Admission, i.OperationID, i.TaskID, i.Digest, i.Action, i.Binding, i.Parent, i.Expected}, op.Lineage, op.Receipt, op.Settled}
	}
	body, _ := json.Marshal(old)
	encoded, _ := json.Marshal(struct {
		Image  oldImage
		SHA256 string
	}{old, filesystemHash(body)})
	legacy := append(encoded, '\n')
	if !bytes.Equal(legacy, m.data) || bytes.Contains(legacy, []byte("ExactDispatchID")) {
		t.Fatal("zero guard changed canonical legacy bytes")
	}
	if _, err := filesystemDecode(legacy); err != nil {
		t.Fatal("old image no longer reads", err)
	}
	if _, err := newFilesystem(&filesystemMemory{data: legacy}, "dev"); err != nil {
		t.Fatal("legacy reopen refused", err)
	}
}

func TestExactGuardCanonicalReopenKnownRefusedAndUnknown(t *testing.T) {
	for _, action := range []task.Action{task.Cancel, task.Deliver} {
		for _, state := range []task.ReceiptState{task.Known, task.Rejected, task.Uncertain} {
			t.Run(string(action)+"/"+string(state), func(t *testing.T) {
				j, m := filesystemFixture(t)
				filesystemLaunch(t, j, task.Codex)
				if action == task.Deliver {
					filesystemComplete(t, j)
				}
				before, _ := j.Read(filesystemCtx, "task")
				next := before.Task
				i := task.Intent{Admission: next.Admission.Binding, OperationID: "guarded", TaskID: "task", Digest: strings.Repeat("b", 64), Action: action, Binding: next.Binding, Parent: next.Parent, Expected: next.Reference, ExactDispatchID: next.DispatchID}
				if action == task.Cancel {
					next.Admission.State = task.AdmissionRevoked
				}
				if out, err := j.Admit(filesystemCtx, i, before.Revision, next); err != nil || !out.Claimed {
					t.Fatal(out, err)
				}
				if state != task.Uncertain {
					r := task.Receipt{State: state}
					if state == task.Rejected {
						r.Code = "CONTROLLED_REFUSAL"
					} else {
						r.Reference = i.Expected
						if action == task.Cancel {
							r.Lifecycle = task.Running
							r.CancelRequested = true
							next.CancelRequested = true
							if err := j.Progress(filesystemCtx, i.OperationID, i.Expected); err != nil {
								t.Fatal(err)
							}
						}
					}
					if action == task.Deliver {
						next.DeliveryDispatchID = next.DispatchID
					}
					if err := j.Finish(filesystemCtx, i.OperationID, r, next); err != nil {
						t.Fatal(err)
					}
				}
				writes := m.writes
				original := bytes.Clone(m.data)
				reopened, err := newFilesystem(m, "dev")
				if err != nil {
					t.Fatal("guarded canonical image did not reopen", err)
				}
				owner, err := New(reopened, "task")
				if err != nil {
					t.Fatal(err)
				}
				a := i.Admission
				route, err := owner.Select(task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID})
				if err != nil {
					t.Fatal(err)
				}
				op, err := route.Lookup(filesystemCtx, "guarded")
				if err != nil || op.Intent != i || op.Receipt.State != state || op.Settled != (state != task.Uncertain) {
					t.Fatal("reopen changed guarded evidence", op, err)
				}
				if err := route.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error {
					if b != nil {
						t.Fatal("reopen restored positive admission")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if m.writes != writes || !bytes.Equal(original, m.data) {
					t.Fatal("reopen repaired or rewrote image")
				}
				encoded, _ := json.Marshal(i)
				var old preExactIntent
				decoder := json.NewDecoder(bytes.NewReader(encoded))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&old) == nil {
					t.Fatal("old reader silently accepted guarded intent")
				}
			})
		}
	}
}

func TestExactGuardRejectsInvalidCrossedAndPreparedTargets(t *testing.T) {
	for _, variant := range []string{"wrong-action", "malformed-dispatch", "crossed-reference", "missing-original", "foreign-original"} {
		t.Run(variant, func(t *testing.T) {
			j, m := filesystemFixture(t)
			filesystemLaunch(t, j, task.Codex)
			before, _ := j.Read(filesystemCtx, "task")
			next := before.Task
			next.Admission.State = task.AdmissionRevoked
			i := task.Intent{Admission: next.Admission.Binding, OperationID: "guarded", TaskID: "task", Digest: strings.Repeat("b", 64), Action: task.Cancel, Binding: next.Binding, Parent: next.Parent, Expected: next.Reference, ExactDispatchID: next.DispatchID}
			if out, err := j.Admit(filesystemCtx, i, before.Revision, next); err != nil || !out.Claimed {
				t.Fatal(out, err)
			}
			image, err := filesystemDecode(m.data)
			if err != nil {
				t.Fatal(err)
			}
			op := image.Operations["guarded"]
			switch variant {
			case "wrong-action":
				op.Intent.Action = task.Message
			case "malformed-dispatch":
				op.Intent.ExactDispatchID = "bad\x00dispatch"
			case "crossed-reference":
				op.Intent.Expected.TurnID = "foreign"
			case "missing-original":
				op.Intent.ExactDispatchID = "missing"
			case "foreign-original":
				other := image.Operations["create"]
				other.Intent.TaskID = "foreign"
				image.Operations["create"] = other
			}
			image.Operations["guarded"] = op
			if _, err := filesystemEncode(image); !errors.Is(err, task.ErrInvalid) {
				t.Fatal("invalid original guard encoded", err)
			}
		})
	}
	for _, change := range []string{"dispatch", "reference"} {
		t.Run("prepare/"+change, func(t *testing.T) {
			j, m := filesystemFixture(t)
			filesystemLaunch(t, j, task.Codex)
			before, _ := j.Read(filesystemCtx, "task")
			next := before.Task
			next.Admission.State = task.AdmissionRevoked
			i := task.Intent{Admission: next.Admission.Binding, OperationID: "guarded", TaskID: "task", Digest: strings.Repeat("b", 64), Action: task.Cancel, Binding: next.Binding, Parent: next.Parent, Expected: next.Reference, ExactDispatchID: next.DispatchID}
			if change == "dispatch" {
				i.ExactDispatchID = "foreign"
			} else {
				i.Expected.TurnID = "foreign"
			}
			writes := m.writes
			if _, err := j.Admit(filesystemCtx, i, before.Revision, next); !errors.Is(err, task.ErrIdentity) {
				t.Fatal("prepared target was not checked", err)
			}
			after, _ := j.Read(filesystemCtx, "task")
			op, _ := j.Lookup(filesystemCtx, "guarded")
			if *after != *before || op != nil || m.writes != writes {
				t.Fatal("invalid guard published")
			}
		})
	}
}

// The image a filesystem journal of today writes, with every optional record
// present once and absent once. Values show the encoder's choices: HTML and
// line-separator escapes, non-ASCII text, integers above 2^53 and map order.
func goldenImage(t *testing.T) *filesystemImage {
	t.Helper()
	const odd = "a<b>&c\u2028ж"
	admission := task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "farol-turn"}
	binding := task.Binding{Provider: task.Codex, ProfileID: "dev", HostID: "host", ProjectID: "project", WorkspaceID: "writer",
		Project:    task.Root{Path: "/fixture/" + odd, Device: "1", Inode: "18446744073709551615", GitCommonDirectory: "/fixture/git"},
		Writer:     task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/git"},
		ModelAlias: "selected", Model: "model", ConfigDigest: "config"}
	bare := binding
	bare.Provider, bare.Effort = task.Claude, "high"
	parent := task.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	ref := task.Reference{ThreadID: "thread", TurnID: "turn"}
	create := task.Intent{Admission: admission, OperationID: "create", TaskID: "task", Digest: strings.Repeat("a", 64), Action: task.Create, Binding: binding, Parent: parent}
	cancel := task.Intent{Admission: admission, OperationID: "cancel", TaskID: "task", Digest: strings.Repeat("b", 64), Action: task.Cancel, Binding: binding, Parent: parent, Expected: ref, ExactDispatchID: "create"}
	first := task.Intent{OperationID: "bare-create", TaskID: "bare", Digest: strings.Repeat("c", 64), Action: task.Create, Binding: bare}
	event := task.ExecutionEvent{RunID: "task", DispatchID: "create", EventID: "event", StreamID: "stream", Generation: 1, SourceSequence: 1, Sequence: 1, TimestampMillis: 9007199254740991, Kind: task.ProviderStarted, Source: task.RuntimeEvidence, Reference: ref}
	plan, err := workflowPlan(wf.Plan{ID: "flow", Parent: wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Steps: []wf.Step{{ID: "step", TaskID: "child", OperationID: "child-run", CancelOperationID: "child-cancel", DeliveryOperationID: "child-deliver", Required: []wf.Capability{wf.CapabilityCreate}, Output: wf.Output{Kind: wf.OutputText, MaxBytes: 1024}}}})
	if err != nil {
		t.Fatal(err)
	}
	return &filesystemImage{ProfileID: "dev", Version: 1, Revision: 18446744073709551615,
		Tasks: map[string]repo.Snapshot{
			"task": {Revision: 9007199254740993, Pending: "cancel", Task: task.Task{Admission: task.ExecutionAdmission{Binding: admission, State: task.AdmissionClosed}, ID: "task", Binding: binding, Parent: parent, Run: task.Run{Reference: ref, Lifecycle: task.Completed, Result: odd, DispatchID: "create"}}},
			"bare": {Revision: 1, Pending: "bare-create", Task: task.Task{ID: "bare", Binding: bare, Run: task.Run{Lifecycle: task.Unknown}}},
		},
		Operations: map[string]filesystemOperation{
			"create": {
				Reservation: task.NativeReservation{OperationID: "create", Admission: admission, DeadlineUnixNano: 9223372036854775807, Seal: task.NativeSeal{Digest: strings.Repeat("d", 64), WorkspaceID: "writer", Root: "/fixture/writer", Cwd: "/fixture/writer/sub", RootIdentity: task.NativeRootIdentity{Device: "1", Inode: "3"}, Write: true}},
				Events:      task.EventLog{StreamID: "stream", Generation: 1, LastSource: 1, LastSequence: 1, Events: []task.ExecutionEvent{event}},
				Intent:      create, Lineage: ref, Settled: true,
				Receipt: task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Completed, Result: odd},
			},
			"cancel":      {Intent: cancel, Receipt: task.Receipt{State: task.Uncertain}},
			"bare-create": {Intent: first, Receipt: task.Receipt{State: task.Uncertain}},
		},
		Workflows: &workflowImage{Capacity: 4, Plans: map[string]WorkflowPlan{"flow": *plan}, Reservations: map[string]workflowLaunch{"child-run": {"flow", "child", "child-run"}}},
	}
}

func TestFilesystemImageGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		image *filesystemImage
		want  string
	}{
		{"empty", filesystemEmpty("dev"), `{"Image":{"ProfileID":"dev","Version":1,"Revision":0,"Tasks":{},"Operations":{}},"SHA256":"a7a4a0829646ffa949d7e032f42daed0eab39ef45115e34db449afc45d59c863"}`},
		{"full", goldenImage(t), `{"Image":{"ProfileID":"dev","Version":1,"Revision":18446744073709551615,"Tasks":{"bare":{"Task":{"Admission":{"Binding":{"OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","TurnID":""},"State":""},"ID":"bare","Binding":{"Provider":"claude","ProfileID":"dev","HostID":"host","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","Device":"1","Inode":"18446744073709551615","GitCommonDirectory":"/fixture/git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/git"},"ModelAlias":"selected","Model":"model","Effort":"high","ConfigDigest":"config"},"Parent":{"ThreadID":"","TurnID":""},"Reference":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""},"Lifecycle":"outcome_unknown","Result":"","DispatchID":"","CancelRequested":false,"DeliveryDispatchID":""},"Revision":1,"Pending":"bare-create"},"task":{"Task":{"Admission":{"Binding":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"State":"closed"},"ID":"task","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","Device":"1","Inode":"18446744073709551615","GitCommonDirectory":"/fixture/git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/git"},"ModelAlias":"selected","Model":"model","Effort":"","ConfigDigest":"config"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Reference":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"Lifecycle":"completed","Result":"a\u003cb\u003e\u0026c\u2028ж","DispatchID":"create","CancelRequested":false,"DeliveryDispatchID":""},"Revision":9007199254740993,"Pending":"cancel"}},"Operations":{"bare-create":{"Intent":{"OperationID":"bare-create","TaskID":"bare","Digest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","Action":"create","Binding":{"Provider":"claude","ProfileID":"dev","HostID":"host","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","Device":"1","Inode":"18446744073709551615","GitCommonDirectory":"/fixture/git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/git"},"ModelAlias":"selected","Model":"model","Effort":"high","ConfigDigest":"config"},"Parent":{"ThreadID":"","TurnID":""},"Expected":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""}},"Lineage":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""},"Receipt":{"State":"outcome_unknown","Code":"","Reference":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""},"Lifecycle":"","Result":"","CancelRequested":false},"Settled":false},"cancel":{"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"cancel","TaskID":"task","Digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","Action":"cancel","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","Device":"1","Inode":"18446744073709551615","GitCommonDirectory":"/fixture/git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/git"},"ModelAlias":"selected","Model":"model","Effort":"","ConfigDigest":"config"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ExactDispatchID":"create"},"Lineage":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""},"Receipt":{"State":"outcome_unknown","Code":"","Reference":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""},"Lifecycle":"","Result":"","CancelRequested":false},"Settled":false},"create":{"Reservation":{"OperationID":"create","Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"Seal":{"Digest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","WorkspaceID":"writer","Root":"/fixture/writer","Cwd":"/fixture/writer/sub","RootIdentity":{"Device":"1","Inode":"3"},"Write":true},"DeadlineUnixNano":9223372036854775807},"Events":{"StreamID":"stream","Generation":1,"LastSource":1,"LastSequence":1,"SourceGap":false,"Events":[{"RunID":"task","DispatchID":"create","EventID":"event","StreamID":"stream","Generation":1,"SourceSequence":1,"Sequence":1,"TimestampMillis":9007199254740991,"Kind":"provider_started","ReportedLifecycle":"","Source":"provider_runtime","Reference":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ItemID":"","HasExitCode":false,"ExitCode":0,"PlanSteps":0,"CompletedSteps":0}]},"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"create","TaskID":"task","Digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Action":"create","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","Device":"1","Inode":"18446744073709551615","GitCommonDirectory":"/fixture/git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/git"},"ModelAlias":"selected","Model":"model","Effort":"","ConfigDigest":"config"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""}},"Lineage":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"Receipt":{"State":"known","Code":"","Reference":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"Lifecycle":"completed","Result":"a\u003cb\u003e\u0026c\u2028ж","CancelRequested":false},"Settled":true}},"Workflows":{"Capacity":4,"Plans":{"flow":{"Plan":{"ID":"flow","Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Steps":[{"ID":"step","TaskID":"child","OperationID":"child-run","CancelOperationID":"child-cancel","DeliveryOperationID":"child-deliver","Dependencies":null,"Required":["create"],"Output":{"Kind":"text","MaxBytes":1024}}]},"SHA256":"33a88248af121758cad9c85264b7be53a02301a5c20655f374830e3d03ae1370"}},"Reservations":{"child-run":{"WorkflowID":"flow","TaskID":"child","OperationID":"child-run"}}}},"SHA256":"6ec4d30fc00fc1f62581e89774f830513906bf1112e694d57d0f0492371de976"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := filesystemEncode(tc.image)
			if err != nil || string(got) != tc.want+"\n" {
				t.Errorf("changed bytes: Image%s %s %v", map[string]string{"empty": "Empty", "full": "Full"}[tc.name], strings.TrimSuffix(string(got), "\n"), err)
			}
			read, err := filesystemDecode([]byte(tc.want + "\n"))
			if err != nil || !reflect.DeepEqual(read, tc.image) {
				t.Fatal("record written today no longer reads", err)
			}
		})
	}
}

// Admission stores an operation with most fields zero, so only a full value
// proves that neither direction of the record drops one.
func TestFilesystemOperationMapsEveryField(t *testing.T) {
	image := goldenImage(t)
	want := image.Operations["create"].operation()
	value := reflect.ValueOf(want)
	for i := range value.NumField() {
		if value.Field(i).IsZero() {
			t.Fatal("fixture leaves a field zero", value.Type().Field(i).Name)
		}
	}
	if got := filesystemStored(want).operation(); !reflect.DeepEqual(got, want) {
		t.Fatalf("mapped %+v", got)
	}
	if !reflect.DeepEqual(filesystemStored(want), image.Operations["create"]) {
		t.Fatal("stored record differs")
	}
}

// A journal that holds a native reservation is still read, and a partial or
// crossed one is refused.
func TestNativeReservationSerializationRejectsPartialAndCrossedRecords(t *testing.T) {
	i, next := filesystemCreate(task.Claude)
	image := filesystemEmpty("dev")
	image.Revision, next.Reference = 1, task.Reference{}
	image.Tasks[i.TaskID] = repo.Snapshot{Task: next, Revision: 1, Pending: i.OperationID}
	proof := task.NativeReservation{OperationID: i.OperationID, Admission: i.Admission,
		Seal:             task.NativeSeal{Digest: strings.Repeat("c", 64), WorkspaceID: i.Binding.WorkspaceID, Root: i.Binding.Writer.Path, Cwd: i.Binding.Writer.Path + "/subdir", RootIdentity: task.NativeRootIdentity{Device: i.Binding.Writer.Device, Inode: i.Binding.Writer.Inode}, Write: true},
		DeadlineUnixNano: 1800000000123456789}
	image.Operations[i.OperationID] = filesystemOperation{Reservation: proof, Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	encoded, err := filesystemEncode(image)
	if err != nil {
		t.Fatal(err)
	}
	if decoded, err := filesystemDecode(encoded); err != nil || decoded.Operations[i.OperationID].Reservation != proof {
		t.Fatal("stored proof was not read", err)
	}
	for name, mutate := range map[string]func(*task.NativeReservation){
		"partial":      func(v *task.NativeReservation) { *v = task.NativeReservation{OperationID: v.OperationID} },
		"crossed-turn": func(v *task.NativeReservation) { v.Admission.TurnID = "other" },
		"crossed-root": func(v *task.NativeReservation) { v.Seal.RootIdentity.Inode = "9" },
	} {
		t.Run(name, func(t *testing.T) {
			image, err := filesystemDecode(encoded)
			if err != nil {
				t.Fatal(err)
			}
			op := image.Operations[i.OperationID]
			mutate(&op.Reservation)
			image.Operations[i.OperationID] = op
			body, _ := json.Marshal(image)
			data, _ := json.Marshal(filesystemEnvelope{*image, filesystemHash(body)})
			if _, err := filesystemDecode(append(data, '\n')); !errors.Is(err, task.ErrUnknown) {
				t.Fatal("malformed proof decoded", err)
			}
		})
	}
}
