package task

// In-memory storage proves journal logic only, not fsync, native filesystem,
// locking, host/process/provider lifetime or installed-state acceptance.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

var filesystemCtx = context.Background()

type filesystemMemory struct {
	data                             []byte
	uncertain, failBefore, failAfter bool
	unreadable                       bool
	reads, writes                    int
	// publishing runs once, inside the next publication.
	publishing func()
}

func (m *filesystemMemory) Read() ([]byte, bool, error) {
	m.reads++
	if m.unreadable {
		return nil, true, task.ErrUnknown
	}
	return bytes.Clone(m.data), m.uncertain, nil
}
func (m *filesystemMemory) Publish(data []byte) error {
	m.writes++
	if hook := m.publishing; hook != nil {
		m.publishing = nil
		hook()
	}
	if m.failBefore {
		m.uncertain = true
		return task.ErrUnknown
	}
	m.data = bytes.Clone(data)
	if m.failAfter {
		m.uncertain = true
		return task.ErrUnknown
	}
	return nil
}
func (*filesystemMemory) Close() error { return nil }
func filesystemFixture(t *testing.T) (*Filesystem, *filesystemMemory) {
	t.Helper()
	data, err := filesystemEncode(filesystemEmpty("dev"))
	if err != nil {
		t.Fatal(err)
	}
	m := &filesystemMemory{data: data}
	j, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	return j, m
}
func filesystemBinding(p task.Provider) task.Binding {
	return task.Binding{Provider: p, ProfileID: "dev", HostID: "host", ProjectID: "project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected", Model: "selected-model", Effort: "high", ConfigDigest: "config"}
}
func filesystemCreate(p task.Provider) (task.Intent, task.Task) {
	i := task.Intent{OperationID: "create", TaskID: "task", Action: task.Create, Binding: filesystemBinding(p), Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Admission: task.AdmissionBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"}, Digest: strings.Repeat("a", 64)}
	return i, task.Task{ID: i.TaskID, Binding: i.Binding, Parent: i.Parent, Admission: task.ExecutionAdmission{Binding: i.Admission, State: task.AdmissionActive}, Run: task.Run{Lifecycle: task.Unknown}}
}
func filesystemReference(p task.Provider, id string) task.Reference {
	if p == task.Codex {
		return task.Reference{ThreadID: "thread", TurnID: id}
	}
	return task.Reference{SessionID: "session", InvocationID: id}
}
func filesystemLaunch(t *testing.T, j *Filesystem, p task.Provider) task.Task {
	t.Helper()
	i, next := filesystemCreate(p)
	a, err := j.Admit(filesystemCtx, i, 0, next)
	if err != nil || !a.Claimed {
		t.Fatalf("admit: %+v %v", a, err)
	}
	ref := filesystemReference(p, i.OperationID)
	if err := j.Progress(filesystemCtx, i.OperationID, ref); err != nil {
		t.Fatal(err)
	}
	next.Reference, next.Lifecycle, next.DispatchID = ref, task.Running, i.OperationID
	if err := j.Finish(filesystemCtx, i.OperationID, task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, next); err != nil {
		t.Fatal(err)
	}
	return next
}
func filesystemComplete(t *testing.T, j *Filesystem) task.Task {
	t.Helper()
	before, err := j.Read(filesystemCtx, "task")
	if err != nil {
		t.Fatal(err)
	}
	next := before.Task
	next.Lifecycle, next.Result = task.Completed, "retained first result"
	if next.Admission.State != task.AdmissionRevoked {
		next.Admission.State = task.AdmissionClosed
	}
	if err := j.Observe(filesystemCtx, *before, next); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestFilesystemLogicUnknownPublicationFencesWrites(t *testing.T) {
	for _, after := range []bool{false, true} {
		name := "before-image"
		if after {
			name = "after-image"
		}
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			i, next := filesystemCreate(task.Codex)
			m.failBefore, m.failAfter = !after, after
			if _, err := j.Admit(filesystemCtx, i, 0, next); !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			op, err := j.Lookup(filesystemCtx, i.OperationID)
			if after {
				if err != nil || op == nil || op.Settled {
					t.Fatalf("retained: %+v %v", op, err)
				}
			} else if !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			if _, err := j.Lookup(filesystemCtx, "new-key"); !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			m.failBefore, m.failAfter, m.uncertain = false, false, false
			other := i
			other.OperationID = "new-key"
			if _, err := j.Admit(filesystemCtx, other, 0, next); !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			if m.writes != 1 {
				t.Fatal("publication retried")
			}
		})
	}
}

func TestFilesystemLogicCorruptPartialAndUnknownFormat(t *testing.T) {
	j, m := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	valid := bytes.Clone(m.data)
	for _, test := range []struct {
		name string
		data []byte
	}{
		{"empty", nil}, {"partial", valid[:len(valid)/2]}, {"case-alias", bytes.Replace(valid, []byte("Version"), []byte("version"), 1)},
		{"version", bytes.Replace(valid, []byte("Version"), []byte("Future"), 1)},
		{"trailing", append(bytes.Clone(valid), []byte("{}")...)}, {"invalid-utf8", append(bytes.Clone(valid), 0xff)},
	} {
		t.Run(test.name, func(t *testing.T) {
			storage := &filesystemMemory{data: test.data}
			if _, err := newFilesystem(storage, "dev"); !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			if storage.writes != 0 {
				t.Fatal("corruption repaired")
			}
		})
	}
	var envelope filesystemEnvelope
	_ = json.Unmarshal(valid, &envelope)
	op := envelope.Image.Operations["create"]
	op.Intent.TaskID = "missing"
	envelope.Image.Operations["create"] = op
	body, _ := json.Marshal(envelope.Image)
	envelope.SHA256 = digest.Of(body)
	bad, _ := json.Marshal(envelope)
	bad = append(bad, byte(10))
	if _, err := newFilesystem(&filesystemMemory{data: bad}, "dev"); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("checksum authorized inconsistent state")
	}
}
func TestFilesystemLogicUnknownMarkerMissingAndClose(t *testing.T) {
	j, m := filesystemFixture(t)
	m.uncertain = true
	if op, err := j.Lookup(filesystemCtx, "missing"); op != nil || !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Read(filesystemCtx, "missing"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := newFilesystem(&filesystemMemory{}, "dev"); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("missing canonical image treated as empty")
	}
}

type filesystemAuthority struct{ binding task.Binding }

func (a filesystemAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}
func (filesystemAuthority) Recheck(context.Context, task.Binding) error { return nil }

type filesystemProvider struct{ ref task.Reference }

func (filesystemProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true}, nil
}
func (p filesystemProvider) DispatchObserved(_ context.Context, _ client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if err := progress(p.ref); err != nil {
		return task.Receipt{}, err
	}
	return task.Receipt{State: task.Known, Reference: p.ref, Lifecycle: task.Running}, nil
}
func (p filesystemProvider) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	return client.Observation{Reference: p.ref, Lifecycle: task.Completed, Result: "final"}, nil
}
func TestFilesystemLogicConcreteOwnerComposition(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	r, _ := o.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"})
	binding := filesystemBinding(task.Codex)
	s := turnOver(t, r, filesystemAuthority{binding}, filesystemProvider{filesystemReference(task.Codex, "create")})
	if _, err := s.Apply(filesystemCtx, createEffect("bounded fixture")); err != nil {
		t.Fatal(err)
	}
	var active bool
	if err := r.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { active = b != nil; return nil }); err != nil || !active {
		t.Fatal("selected owner did not publish")
	}
	result, err := observed(filesystemCtx, r, filesystemProvider{filesystemReference(task.Codex, "create")}, "task")
	if err != nil || !result.Lifecycle.Terminal() || result.Result != "final" {
		t.Fatalf("result: %+v %v", result, err)
	}
	if err := r.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { active = b != nil; return nil }); err != nil || active {
		t.Fatal("terminal result did not close owner")
	}
}

func TestFilesystemLogicUnsupportedVersionDuplicateAndChecksum(t *testing.T) {
	j, m := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	var env filesystemEnvelope
	if err := json.Unmarshal(m.data, &env); err != nil {
		t.Fatal(err)
	}
	env.Image.Version = 2
	body, _ := json.Marshal(env.Image)
	env.SHA256 = digest.Of(body)
	unsupported, _ := json.Marshal(env)
	unsupported = append(unsupported, byte(10))
	var duplicate = append([]byte{'{'}, m.data[1:]...)
	// Add a repeated top-level Image field to an otherwise canonical image.
	imageJSON, _ := json.Marshal(env.Image)
	duplicate = append([]byte{'{', '"', 'I', 'm', 'a', 'g', 'e', '"', ':'}, imageJSON...)
	duplicate = append(duplicate, ',')
	duplicate = append(duplicate, m.data[1:]...)
	var original filesystemEnvelope
	_ = json.Unmarshal(m.data, &original)
	original.SHA256 = strings.Repeat("0", 64)
	checksum, _ := json.Marshal(original)
	checksum = append(checksum, byte(10))
	for _, data := range [][]byte{unsupported, duplicate, checksum} {
		store := &filesystemMemory{data: data}
		if _, err := newFilesystem(store, "dev"); !errors.Is(err, task.ErrUnknown) {
			t.Fatal(err)
		}
		if store.writes != 0 {
			t.Fatal("unsupported/corrupt image repaired")
		}
	}
}

// The journal is held to the identity the profile qualified, not to the path
// alone.
func TestSelectedRootCarriesTheQualifiedIdentity(t *testing.T) {
	got := selectedRoot(profile.Root{Path: "/fixture/task", ProfileID: "profile", Device: 1, Inode: 2, OwnerUID: 3})
	if got != (FilesystemRoot{ProfileID: "profile", Path: "/fixture/task", Device: 1, Inode: 2}) {
		t.Fatal(got)
	}
	if j, err := OpenSelected(profile.Root{}); j != nil || err == nil {
		t.Fatal("unqualified root opened", j, err)
	}
}

func TestFilesystemLogicReportsDamageFromMemoryAndKeepsIt(t *testing.T) {
	for name, c := range map[string]struct {
		damage     func(*filesystemMemory)
		unreadable bool
	}{
		"read":        {func(m *filesystemMemory) { m.unreadable = true }, true},
		"decode":      {func(m *filesystemMemory) { m.data = []byte("{}") }, true},
		"publication": {func(m *filesystemMemory) { m.uncertain = true }, false},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			if j.Fenced() || j.Unreadable() {
				t.Fatal("fresh journal damaged")
			}
			saved := *m
			c.damage(m)
			_, _ = j.Read(filesystemCtx, "task")
			*m = saved
			if _, err := j.Read(filesystemCtx, "task"); err != nil && !errors.Is(err, task.ErrUnknown) {
				t.Fatal(err)
			}
			if !j.Fenced() || j.Unreadable() != c.unreadable {
				t.Fatal("damage", j.Fenced(), j.Unreadable())
			}
		})
	}
	j, _ := filesystemFixture(t)
	if err := j.Close(); err != nil || !j.Fenced() || j.Unreadable() {
		t.Fatal("closed journal", err, j.Fenced(), j.Unreadable())
	}
}
