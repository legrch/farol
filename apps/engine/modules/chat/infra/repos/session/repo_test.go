//go:build darwin || linux

package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/tests/support/retained"
)

var (
	ctx     = context.Background()
	binding = session.Binding{
		OwnerID:           "owner-1",
		TaskID:            "task-1",
		HostThreadID:      "thread-1",
		SessionID:         "session-1",
		ProviderProfileID: "profile-1",
		ModelID:           "model-1",
		Mode:              "standard",
	}
	asked = session.Request{
		OperationID:    "operation-1",
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary-1",
	}
)

func otherBinding(task string) session.Binding {
	other := binding
	other.TaskID, other.SessionID = task, "session-"+task
	return other
}

func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// root is a private directory, as the store's parent is.
func root(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	check(t, os.Chmod(directory, 0o700))
	return directory
}

// put leaves a file exactly as a test wants it, whatever the umask.
func put(t *testing.T, path string, data string, mode os.FileMode) {
	t.Helper()
	check(t, os.WriteFile(path, []byte(data), 0o600))
	check(t, os.Chmod(path, mode))
}

func listed(t *testing.T, directory string) []string {
	t.Helper()
	var names []string
	for _, entry := range must(os.ReadDir(directory))(t) {
		names = append(names, entry.Name())
	}
	return names
}

type entry struct {
	path      string
	text      string
	mode      os.FileMode
	directory bool
}

func snapshot(t *testing.T, directory string) []entry {
	t.Helper()
	var out []entry
	var walk func(string)
	walk = func(at string) {
		for _, name := range listed(t, filepath.Join(directory, at)) {
			relative := filepath.Join(at, name)
			full := filepath.Join(directory, relative)
			info := must(os.Lstat(full))(t)
			if info.IsDir() {
				out = append(out, entry{
					path:      relative,
					mode:      info.Mode().Perm(),
					directory: true,
				})
				walk(relative)
				continue
			}
			out = append(out, entry{
				path: relative,
				mode: info.Mode().Perm(),
				text: string(must(os.ReadFile(full))(t)),
			})
		}
	}
	walk("")
	return out
}

// opened is a store under dir, as a new process would open it.
func opened(t *testing.T, dir string, change ...func(*Limits)) *Repo {
	t.Helper()
	limits := Defaults()
	for _, c := range change {
		c(&limits)
	}
	s, err := New(dir, limits)
	check(t, err)
	return s
}

// as makes a store another process with its own view of who is alive.
func as(s *Repo, pid int64, instance byte, alive bool) *Repo {
	s.processID, s.instance = pid, strings.Repeat(string(instance), 32)
	s.alive = func(int64) bool { return alive }
	return s
}

func refusal(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || err.Error() != code || failure.Of(err) != failure.Refused {
		t.Errorf("%v (%v) want refused %s", err, failure.Of(err), code)
	}
}

func doubt(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || (code != "" && err.Error() != code) || failure.Of(err) != failure.Unknown {
		t.Errorf("%v (%v) want unproven %s", err, failure.Of(err), code)
	}
}

func content(goal string) session.Content {
	return session.Content{
		Goal:         goal,
		NextSafeStep: "continue",
	}
}

// laid writes a record an earlier version left.
func laid(t *testing.T, path string, data []byte) {
	t.Helper()
	check(t, retained.Write(path, data))
}

// requestedSession is a session whose summary of request was asked for.
func requestedSession(t *testing.T, from session.Session, request session.Request) session.Session {
	t.Helper()
	out, err := retained.Begun(from, request).RequestCheckpoint()
	check(t, err)
	return out
}

func envelope(t *testing.T, requested session.Session, id string, at float64) session.Envelope {
	t.Helper()
	out, err := session.NewEnvelope(requested, content("goal of "+id), session.Metadata{
		CheckpointID:        id,
		ProviderOperationID: "provider-" + id,
		ParentCheckpointID:  requested.LastCheckpointID(),
		SourceCursor:        "cursor-" + id,
		CreatedAt:           at,
	})
	check(t, err)
	valid, err := session.ValidateEnvelope(out.Value(), Defaults().Content)
	check(t, err)
	return valid
}

func loose(t *testing.T, b session.Binding, id string, at float64) session.Envelope {
	t.Helper()
	request := session.Request{
		OperationID:    "operation-" + id,
		Source:         session.RetainedAgent,
		SourceBoundary: "message-" + id,
	}
	return envelope(t, requestedSession(t, session.New(b), request), id, at)
}

func original(request session.Request) session.Original {
	return session.Original{
		OperationID:    request.OperationID,
		Binding:        binding,
		Source:         request.Source,
		SourceBoundary: request.SourceBoundary,
		Variant:        session.ReplacementHistory,
		History: []any{codec.Object{{
			Name:  "content",
			Value: "history of " + request.OperationID,
		}}},
	}
}

// flight is one compaction driven through the store as the use case drives it.
type flight struct {
	t          *testing.T
	s          *Repo
	grant      session.Grant
	current    session.Session
	request    session.Request
	checkpoint session.Envelope
}

// admit takes the lease and keeps the original of the next compaction.
func admit(t *testing.T, s *Repo, request session.Request) *flight {
	t.Helper()
	currentPtr, err := s.FindSession(ctx, binding)
	found := currentPtr != nil
	var current session.Session
	if currentPtr != nil {
		current = *currentPtr
	}
	check(t, err)
	if !found {
		current = session.New(binding)
	}
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: current.SourceEpoch(),
		Request:     request,
	})
	check(t, err)
	if got.Grant == nil {
		t.Fatalf("not admitted: %+v", got)
	}
	f := &flight{
		t:       t,
		s:       s,
		grant:   *got.Grant,
		current: current,
		request: request,
	}
	laid(t, disk.Keyed(s.layout.Originals(binding), request.OperationID), retained.Original(original(request)))
	return f
}

func (f *flight) save(next session.Session, err error) {
	f.t.Helper()
	check(f.t, err)
	f.current = next
	check(f.t, f.s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  next,
		Grant: &f.grant,
	}))
}

// validated asks for the summary and records the checkpoint it gave.
func (f *flight) validated(id string, at float64) *flight {
	f.t.Helper()
	f.save(retained.Begun(f.current, f.request), nil)
	f.save(f.current.RequestCheckpoint())
	f.save(f.current.MarkSummaryDispatchObserved())
	f.checkpoint = envelope(f.t, f.current, id, at)
	f.save(f.current.RecordValidatedCheckpoint(f.checkpoint.Identity()))
	return f
}

func (f *flight) offered() *flight {
	f.t.Helper()
	check(f.t, f.s.PutCheckpoint(ctx, f.checkpoint))
	f.save(f.current.MarkCheckpointStored())
	f.save(retained.Offered(f.current), nil)
	return f
}

func (f *flight) retired() *flight {
	f.t.Helper()
	f.save(retained.Confirmed(f.current, "host-"+f.request.OperationID), nil)
	f.save(f.current.MarkOldEpochRetired())
	return f
}

func (f *flight) release() {
	f.t.Helper()
	check(f.t, f.s.ReleaseGrant(ctx, f.grant))
}

func numbered(index int) session.Request {
	n := string(rune('0' + index))
	return session.Request{
		OperationID:    "operation-" + n,
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary-" + n,
	}
}

// cycle completes one whole compaction.
func cycle(t *testing.T, s *Repo, index int) *flight {
	t.Helper()
	f := admit(t, s, numbered(index)).validated("checkpoint-"+string(rune('0'+index)), float64(index*1000)).offered().retired()
	f.save(f.current.ActivateNextEpoch())
	f.release()
	return f
}

// files is every record under a directory with its bytes.
func files(t *testing.T, directory string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, e := range snapshot(t, directory) {
		if !e.directory {
			out[e.path] = e.text
		}
	}
	return out
}

func matching(all map[string]string, part string) []string {
	var out []string
	for path := range all {
		if strings.Contains(path, part) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

func TestNewRefusesARelativeRootAndABadBudget(t *testing.T) {
	_, err := New("relative", Defaults())
	refusal(t, err, "CONTEXT_STATE_ROOT_NOT_ABSOLUTE")
	limits := Defaults()
	limits.Retention = 0
	_, err = New(t.TempDir(), limits)
	refusal(t, err, "CHECKPOINT_RETENTION_INVALID")
}

func TestSurvivesANewStoreWithExactBindingAndPrivateModes(t *testing.T) {
	dir := filepath.Join(root(t), "state")
	first := opened(t, dir)
	saved := requestedSession(t, session.New(binding), asked)
	check(t, first.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  saved,
		Grant: nil,
	}))
	stored := loose(t, binding, "checkpoint-1", 1000)
	check(t, first.PutCheckpoint(ctx, stored))
	got, err := first.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	check(t, first.ReleaseGrant(ctx, *got.Grant))

	again := opened(t, dir)
	loadedPtr, err := again.FindSession(ctx, binding)
	found := loadedPtr != nil
	var loaded session.Session
	if loadedPtr != nil {
		loaded = *loadedPtr
	}
	check(t, err)
	if !found || string(session.Encode(loaded.Value())) != string(session.Encode(saved.Value())) {
		t.Errorf("session %s", session.Encode(loaded.Value()))
	}
	read, found, err := again.checkpoint(binding, "checkpoint-1")
	check(t, err)
	if !found || !same(read, stored) {
		t.Error("checkpoint")
	}
	foreign := binding
	foreign.TaskID = "task-harbor"
	if storedSession, err := again.FindSession(ctx, foreign); storedSession != nil || err != nil {
		t.Errorf("foreign session %v %v", found, err)
	}
	if _, found, err := again.checkpoint(foreign, "checkpoint-1"); found || err != nil {
		t.Errorf("foreign checkpoint %v %v", found, err)
	}
	for _, e := range snapshot(t, dir) {
		want := os.FileMode(0o600)
		if e.directory {
			want = 0o700
		}
		if e.mode != want {
			t.Errorf("%s: %v", e.path, e.mode)
		}
	}
}

// A directory is durable before anything in it is answered done: its parent is
// synced, up to the first one that was already there.
func TestNewDirectoriesAreDurableBeforeDone(t *testing.T) {
	base := root(t)
	dir := filepath.Join(base, "state", "context")
	s := opened(t, dir)
	var steps []string
	fail := "parent"
	s.disk = disk.Over(func(step string, do func() error) error {
		steps = append(steps, step)
		if step == fail {
			return errors.New("no sync")
		}
		return do()
	})
	count := func() int {
		n := 0
		for _, step := range steps {
			if step == "parent" {
				n++
			}
		}
		steps = steps[:0]
		return n
	}
	refusal(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}), "no sync")
	if got := files(t, base); len(got) != 0 {
		t.Errorf("wrote %v", got)
	}
	count()
	fail = ""
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	// state, context, tasks and the task, all before the record is created.
	if at := slices.Index(steps, "create"); at != 4 {
		t.Errorf("steps %v", steps)
	}
	if n := count(); n != 4 {
		t.Errorf("%d parents synced", n)
	}
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	if n := count(); n != 0 {
		t.Errorf("%d parents synced again", n)
	}
	// Another store cannot know that they were synced.
	again := opened(t, dir)
	again.disk = s.disk
	check(t, again.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	if n := count(); n != 4 {
		t.Errorf("%d parents synced by a new store", n)
	}
	// A directory made anew is synced anew.
	check(t, os.RemoveAll(s.layout.Task(binding)))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	if n := count(); n != 1 {
		t.Errorf("%d parents synced after removal", n)
	}
}

// What is above the root is left as it is.
func TestTheStateDirectoryAboveTheRootKeepsItsMode(t *testing.T) {
	base := root(t)
	check(t, os.Chmod(base, 0o750))
	check(t, opened(t, filepath.Join(base, "context")).SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	if info := must(os.Lstat(base))(t); info.Mode().Perm() != 0o750 {
		t.Errorf("mode %v", info.Mode())
	}
}

func TestACanceledCallChangesNothing(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	calls := []func() error{
		func() error { _, err := s.FindSession(canceled, binding); return err },
		func() error {
			return s.SaveSession(canceled, repoport.SaveSessionParams{
				Next:  session.New(binding),
				Grant: nil,
			})
		},
		func() error {
			_, err := s.AdmitAttempt(canceled, session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     asked,
			})
			return err
		},
		func() error { return s.ReleaseGrant(canceled, session.Grant{}) },
		func() error { return s.PutCheckpoint(canceled, session.Envelope{}) },
		func() error {
			_, err := s.FindOriginal(canceled, repoport.TraceParams{
				Binding:     binding,
				OperationID: "o",
			})
			return err
		},
		func() error {
			_, err := s.FindSummary(canceled, repoport.TraceParams{
				Binding:     binding,
				OperationID: "o",
			})
			return err
		},
		func() error {
			return s.DeleteSummary(canceled, repoport.TraceParams{
				Binding:     binding,
				OperationID: "o",
			})
		},
		func() error {
			_, err := s.FindAttempt(canceled, repoport.TraceParams{
				Binding:     binding,
				OperationID: "o",
			})
			return err
		},
		func() error { _, err := s.ListAttempts(canceled, binding); return err },
		func() error {
			return s.DeleteAttempt(canceled, repoport.TraceParams{
				Binding:     binding,
				OperationID: "o",
			})
		},
		func() error { _, err := s.ListTasks(canceled); return err },
		func() error { return s.DeleteTask(canceled, binding) },
		func() error {
			_, err := s.SweepTasks(canceled, repoport.SweepTasksParams{
				Live:       Inventory{Loaded: true},
				BindingFor: otherBinding,
			})
			return err
		},
	}
	for i, call := range calls {
		if err := call(); !errors.Is(err, context.Canceled) || failure.Of(err) != failure.Refused {
			t.Errorf("%d: %v", i, err)
		}
	}
	if got := files(t, dir); len(got) != 0 {
		t.Errorf("wrote %v", got)
	}
}

// The store is the one the use case asks for.
var _ repoport.ContextStore = (*Repo)(nil)

// The folder the product keeps its state in may be a link: only what is under
// the root is private to the store.
func TestARootUnderALinkedFolderIsWritten(t *testing.T) {
	base := root(t)
	check(t, os.Mkdir(filepath.Join(base, "real"), 0o700))
	check(t, os.Symlink("real", filepath.Join(base, "linked")))
	s := opened(t, filepath.Join(base, "linked", "context"))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	if storedSession, err := s.FindSession(ctx, binding); storedSession == nil || err != nil {
		t.Error(storedSession != nil, err)
	}
}
