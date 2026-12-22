package boot

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

// These are deterministic in-memory ports: no files, native descriptors,
// application, provider, clock, or scratch allocation by the host OS.
type taskScratchEntry struct {
	parent int
	name   string
}
type taskScratchDouble struct {
	meta           map[int]profile.Metadata
	entries        map[taskScratchEntry]int
	parents        map[int]int
	paths          map[int]string
	opened, closed []int
	calls          []string
	fail           string
	onCall         func(string)
	closeErrors    map[int]bool
	nonempty       bool
	childName      string
}

func newTaskScratchDouble() *taskScratchDouble {
	m := func(inode uint64, uid, mode uint32) profile.Metadata {
		return profile.Metadata{Device: 7, Inode: inode, UID: uid, Mode: profile.DirectoryType | mode}
	}
	return &taskScratchDouble{
		meta:    map[int]profile.Metadata{0: m(1, 0, 0755), 1: m(2, 0, 0755), 2: m(3, 501, 0700)},
		entries: map[taskScratchEntry]int{{0, "app"}: 1, {1, "tmp"}: 2},
		parents: map[int]int{1: 0, 2: 1}, paths: map[int]string{0: "/", 1: "/app", 2: "/app/tmp"},
		closeErrors: map[int]bool{}, childName: "farol-codex-read-" + strings.Repeat("a", 32),
	}
}
func (d *taskScratchDouble) call(op string) error {
	d.calls = append(d.calls, op)
	if d.onCall != nil {
		d.onCall(op)
	}
	if d.fail == op {
		return errors.New("CPU injected failure")
	}
	return nil
}
func (*taskScratchDouble) Uid() uint32 { return 501 }
func (d *taskScratchDouble) OpenRoot() (int, error) {
	if err := d.call("openRoot"); err != nil {
		return -1, err
	}
	d.opened = append(d.opened, 0)
	return 0, nil
}
func (d *taskScratchDouble) OpenDirectory(p int, n string) (int, error) {
	op := "openParent"
	if p == 2 {
		op = "openChild"
	}
	if err := d.call(op); err != nil {
		return -1, err
	}
	fd, ok := d.entries[taskScratchEntry{p, n}]
	if !ok {
		return -1, errors.New("CPU absent")
	}
	d.opened = append(d.opened, fd)
	return fd, nil
}
func (d *taskScratchDouble) Stat(fd int) (profile.Metadata, error) {
	err := d.call("stat")
	return d.meta[fd], err
}
func (d *taskScratchDouble) StatRoot() (profile.Metadata, error) {
	err := d.call("statRoot")
	return d.meta[0], err
}
func (d *taskScratchDouble) StatEntry(p int, n string) (profile.Metadata, error) {
	if err := d.call("statEntry"); err != nil {
		return profile.Metadata{}, err
	}
	var fd int
	var ok bool
	if n == ".." {
		fd, ok = d.parents[p]
	} else {
		fd, ok = d.entries[taskScratchEntry{p, n}]
	}
	if !ok {
		return profile.Metadata{}, errors.New("CPU absent")
	}
	return d.meta[fd], nil
}
func (d *taskScratchDouble) PhysicalPath(fd int) (string, error) {
	err := d.call("physical")
	return d.paths[fd], err
}
func (d *taskScratchDouble) Close(fd int) error {
	d.closed = append(d.closed, fd)
	if err := d.call("close"); err != nil {
		return err
	}
	if d.closeErrors[fd] {
		return errors.New("CPU unknown close")
	}
	return nil
}
func (d *taskScratchDouble) name() (string, error) { err := d.call("name"); return d.childName, err }
func (d *taskScratchDouble) mkdir(p int, n string) error {
	if err := d.call("mkdir"); err != nil {
		return err
	}
	key := taskScratchEntry{p, n}
	if _, ok := d.entries[key]; ok {
		return errors.New("CPU collision; never adopt")
	}
	d.meta[3] = profile.Metadata{Device: 7, Inode: 4, UID: 501, Mode: profile.DirectoryType | 0700}
	d.entries[key] = 3
	d.parents[3] = p
	d.paths[3] = d.paths[p] + "/" + n
	return nil
}
func (d *taskScratchDouble) empty(fd int) error {
	if err := d.call("empty"); err != nil {
		return err
	}
	if fd != 3 {
		return errors.New("CPU wrong pin")
	}
	if d.nonempty {
		return taskScratchFailure(TaskReadScratchNonEmpty)
	}
	return nil
}

func requireTaskScratchCode(t *testing.T, err error, code TaskReadScratchCode) {
	t.Helper()
	if !errors.Is(err, code) {
		t.Fatalf("expected %s, got %v", code, err)
	}
	var f *TaskReadScratchFailure
	if !errors.As(err, &f) || f.Retry() != "never" {
		t.Fatalf("missing nonretryable classification: %v", err)
	}
}
func taskScratchJoined() TaskReadScratchJoined {
	return TaskReadScratchJoined{OriginalClientExit: true, ReadHandlersDrained: true}
}
func requireTaskScratchCloses(t *testing.T, d *taskScratchDouble) {
	t.Helper()
	want := append([]int(nil), d.opened...)
	for i, j := 0, len(want)-1; i < j; i, j = i+1, j-1 {
		want[i], want[j] = want[j], want[i]
	}
	if !reflect.DeepEqual(want, d.closed) {
		t.Fatalf("original closes: %v, want %v", d.closed, want)
	}
}

func TestTaskReadScratchCPUOneLifetimeRetention(t *testing.T) {
	d := newTaskScratchDouble()
	q := newTaskReadScratch("/app/tmp", d)
	if len(d.calls) != 0 {
		t.Fatal("construction performed I/O")
	}
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if root != (TaskReadScratchRoot{Path: d.paths[3], Device: 7, Inode: 4, OwnerUID: 501, Mode: 0700}) {
		t.Fatalf("unexpected qualified root: %+v", root)
	}
	copyOwner := *q
	again, err := copyOwner.Open(context.Background())
	if err != nil || again != root {
		t.Fatal("original reopen", again, err)
	}
	if !reflect.DeepEqual(d.opened, []int{0, 1, 2, 3}) {
		t.Fatal("replacement open", d.opened)
	}
	count := 0
	for _, call := range d.calls {
		if call == "mkdir" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("allocation count", count)
	}
	retained, err := q.Close(context.Background(), taskScratchJoined())
	if err != nil {
		t.Fatal(err)
	}
	if retained.Child != root || retained.Parent.Path != "/app/tmp" || retained.Parent.Inode != 3 || !retained.Created || !retained.Attempted || !retained.Qualified || !retained.Released || retained.Observation != "" {
		t.Fatalf("retention: %+v", retained)
	}
	requireTaskScratchCloses(t, d)
	calls := len(d.calls)
	r2, e2 := copyOwner.Close(context.Background(), TaskReadScratchJoined{})
	if r2 != retained || e2 != err || len(d.calls) != calls {
		t.Fatal("close retried or changed")
	}
	zero, e := q.Open(context.Background())
	requireTaskScratchCode(t, e, TaskReadScratchClosed)
	if zero != (TaskReadScratchRoot{}) {
		t.Fatal("closed path disclosed")
	}
	if _, ok := d.entries[taskScratchEntry{2, d.childName}]; !ok {
		t.Fatal("successful artifact lost")
	}
}

func TestTaskReadScratchCPUInvalidInputSticky(t *testing.T) {
	for _, path := range []string{"", "/", "relative", "/app/../tmp", "/app/tmp/", "/app/\x00tmp"} {
		t.Run(path, func(t *testing.T) {
			d := newTaskScratchDouble()
			q := newTaskReadScratch(path, d)
			_, err := q.Open(context.Background())
			requireTaskScratchCode(t, err, TaskReadScratchInvalid)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != 0 {
				t.Fatal("invalid input retried")
			}
			r, e := q.Close(context.Background(), taskScratchJoined())
			requireTaskScratchCode(t, e, TaskReadScratchInvalid)
			if !r.Released || r.Created {
				t.Fatal(r)
			}
		})
	}
	q := newTaskReadScratch("/app/tmp", nil)
	_, err := q.Open(context.Background())
	requireTaskScratchCode(t, err, TaskReadScratchUnsupported)
}

func TestTaskReadScratchCPUAllocationFailuresSticky(t *testing.T) {
	for _, phase := range []string{"openRoot", "openParent", "stat", "statRoot", "statEntry", "physical", "name", "mkdir", "openChild", "empty"} {
		t.Run(phase, func(t *testing.T) {
			d := newTaskScratchDouble()
			d.fail = phase
			q := newTaskReadScratch("/app/tmp", d)
			root, err := q.Open(context.Background())
			requireTaskScratchCode(t, err, TaskReadScratchUnavailable)
			if root != (TaskReadScratchRoot{}) {
				t.Fatal("failed allocation disclosed path")
			}
			calls := len(d.calls)
			d.fail = ""
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("failure retried")
			}
			r, e := q.Close(context.Background(), taskScratchJoined())
			requireTaskScratchCode(t, e, TaskReadScratchUnavailable)
			if !r.Released {
				t.Fatal(r)
			}
			requireTaskScratchCloses(t, d)
			if (phase == "openChild" || phase == "empty") && (!r.Created || r.Child.Path == "") {
				t.Fatal("lost failed/unknown artifact", r)
			}
		})
	}
}

func TestTaskReadScratchCPURefusesParentAndChild(t *testing.T) {
	for _, kind := range []string{"parent-owner", "parent-shared", "symlink", "parent-inode", "physical-alias", "child-mode", "child-owner", "child-device", "name", "collision"} {
		t.Run(kind, func(t *testing.T) {
			d := newTaskScratchDouble()
			switch kind {
			case "parent-owner":
				m := d.meta[2]
				m.UID = 502
				d.meta[2] = m
			case "parent-shared":
				m := d.meta[2]
				m.Mode |= 0020
				d.meta[2] = m
			case "symlink":
				m := d.meta[2]
				m.Mode = 0120777
				d.meta[2] = m
			case "parent-inode":
				m := d.meta[2]
				m.Inode = 0
				d.meta[2] = m
			case "physical-alias":
				d.paths[2] = "/APP/tmp"
			case "name":
				d.childName = "../elsewhere"
			case "collision":
				d.entries[taskScratchEntry{2, d.childName}] = 4
			default:
				d.onCall = func(op string) {
					if op == "openChild" {
						m := d.meta[3]
						switch kind {
						case "child-mode":
							m.Mode |= 0040
						case "child-owner":
							m.UID = 502
						case "child-device":
							m.Device = 8
						}
						d.meta[3] = m
					}
				}
			}
			q := newTaskReadScratch("/app/tmp", d)
			root, err := q.Open(context.Background())
			if err == nil || root != (TaskReadScratchRoot{}) {
				t.Fatal("unqualified path returned", root, err)
			}
			calls := len(d.calls)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("refusal retried")
			}
			_, _ = q.Close(context.Background(), taskScratchJoined())
			requireTaskScratchCloses(t, d)
			if kind == "collision" && d.entries[taskScratchEntry{2, d.childName}] != 4 {
				t.Fatal("preexisting child adopted")
			}
		})
	}
}

func TestTaskReadScratchCPUChangedOrNonemptyRetained(t *testing.T) {
	for _, kind := range []string{"named-child", "named-parent", "physical", "up", "metadata", "nonempty", "unknown", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			d := newTaskScratchDouble()
			q := newTaskReadScratch("/app/tmp", d)
			root, err := q.Open(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			code := TaskReadScratchChanged
			switch kind {
			case "named-child":
				d.meta[4] = d.meta[3]
				m := d.meta[4]
				m.Inode = 40
				d.meta[4] = m
				d.entries[taskScratchEntry{2, d.childName}] = 4
			case "named-parent":
				d.meta[4] = d.meta[2]
				m := d.meta[4]
				m.Inode = 40
				d.meta[4] = m
				d.entries[taskScratchEntry{1, "tmp"}] = 4
			case "physical":
				d.paths[3] = "/elsewhere"
			case "up":
				d.parents[3] = 1
			case "metadata":
				m := d.meta[3]
				m.Mode |= 0040
				d.meta[3] = m
			case "nonempty":
				d.nonempty = true
				code = TaskReadScratchNonEmpty
			case "unknown":
				d.fail = "empty"
				code = TaskReadScratchUnavailable
			case "cancel":
				cancel()
				code = TaskReadScratchUnavailable
			}
			r, err := q.Close(ctx, taskScratchJoined())
			requireTaskScratchCode(t, err, code)
			if r.Child != root || !r.Released || r.Observation != code {
				t.Fatal("original identity lost", r)
			}
			requireTaskScratchCloses(t, d)
		})
	}
}

func TestTaskReadScratchCPUScanBoundaryChanges(t *testing.T) {
	for _, kind := range []string{"rename", "cancel", "nonempty"} {
		t.Run(kind, func(t *testing.T) {
			d := newTaskScratchDouble()
			q := newTaskReadScratch("/app/tmp", d)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.onCall = func(op string) {
				if op == "empty" {
					switch kind {
					case "rename":
						d.paths[3] = "/changed"
					case "cancel":
						cancel()
					case "nonempty":
						d.nonempty = true
					}
				}
			}
			root, err := q.Open(ctx)
			if err == nil || root != (TaskReadScratchRoot{}) {
				t.Fatal("scan boundary accepted")
			}
			_, _ = q.Close(context.Background(), taskScratchJoined())
			requireTaskScratchCloses(t, d)
		})
	}
}

func TestTaskReadScratchCPUCloseUnknownAndMissingJoin(t *testing.T) {
	for _, joins := range []TaskReadScratchJoined{{}, {OriginalClientExit: true}, {ReadHandlersDrained: true}} {
		d := newTaskScratchDouble()
		q := newTaskReadScratch("/app/tmp", d)
		_, err := q.Open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		r, e := q.Close(context.Background(), joins)
		requireTaskScratchCode(t, e, TaskReadScratchJoinMissing)
		if r.Released || len(d.closed) != 0 {
			t.Fatal("unjoined pins closed")
		}
		calls := len(d.calls)
		r2, e2 := q.Close(context.Background(), taskScratchJoined())
		if r2 != r || e2 != e || len(d.calls) != calls {
			t.Fatal("terminal refusal upgraded")
		}
	}
	d := newTaskScratchDouble()
	q := newTaskReadScratch("/app/tmp", d)
	_, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.nonempty = true
	d.closeErrors[3] = true
	d.closeErrors[1] = true
	r, e := q.Close(context.Background(), taskScratchJoined())
	requireTaskScratchCode(t, e, TaskReadScratchCloseUnknown)
	requireTaskScratchCode(t, e, TaskReadScratchNonEmpty)
	var unknown *TaskReadScratchFailure
	if !errors.As(e, &unknown) || !unknown.OutcomeUnknown() {
		t.Fatal("unknown descriptor release hidden by inspection failure", e)
	}
	if r.Released || r.Observation != TaskReadScratchNonEmpty {
		t.Fatal(r)
	}
	requireTaskScratchCloses(t, d)
	closed := append([]int(nil), d.closed...)
	_, _ = q.Close(context.Background(), taskScratchJoined())
	if !reflect.DeepEqual(closed, d.closed) {
		t.Fatal("unknown close retried")
	}
}

func TestTaskReadScratchCPUCancellationAllocationAndConcurrentOwner(t *testing.T) {
	for _, phase := range []string{"initial", "mkdir", "openChild"} {
		t.Run(phase, func(t *testing.T) {
			d := newTaskScratchDouble()
			q := newTaskReadScratch("/app/tmp", d)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if phase == "initial" {
				cancel()
			} else {
				d.onCall = func(op string) {
					if op == phase {
						cancel()
					}
				}
			}
			root, err := q.Open(ctx)
			if err == nil || root != (TaskReadScratchRoot{}) {
				t.Fatal("cancelled allocation accepted")
			}
			calls := len(d.calls)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("cancelled attempt retried")
			}
			_, _ = q.Close(context.Background(), taskScratchJoined())
			requireTaskScratchCloses(t, d)
		})
	}
	d := newTaskScratchDouble()
	q := newTaskReadScratch("/app/tmp", d)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := q.Open(context.Background()); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := q.Close(context.Background(), taskScratchJoined()); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if !reflect.DeepEqual(d.opened, []int{0, 1, 2, 3}) {
		t.Fatal("concurrent allocation", d.opened)
	}
	requireTaskScratchCloses(t, d)
}

// The profile boundary's refusal and unknown-cleanup classifications survive
// translation; every other diagnostic collapses to Unavailable.
func TestTaskReadScratchCPUProfileFailureClassification(t *testing.T) {
	for _, test := range []struct {
		cause   error
		code    TaskReadScratchCode
		unknown bool
	}{
		{profile.Fail(profile.Refused), TaskReadScratchRefused, false},
		{profile.Fail(profile.CleanupUnknown), TaskReadScratchCloseUnknown, true},
		{profile.Fail(profile.Unavailable), TaskReadScratchUnavailable, false},
		{profile.Fail(profile.Invalid), TaskReadScratchUnavailable, false},
		{taskScratchFailure(TaskReadScratchNonEmpty), TaskReadScratchNonEmpty, false},
	} {
		got := taskScratchClassify(test.cause)
		requireTaskScratchCode(t, got, test.code)
		var f *TaskReadScratchFailure
		if !errors.As(got, &f) || f.OutcomeUnknown() != test.unknown || got.Error() != string(test.code) {
			t.Fatal("classification changed", test.cause, got)
		}
	}
}

func TestTaskReadScratchCPUMissingOwnerIsInvalid(t *testing.T) {
	var absent *TaskReadScratch
	for _, q := range []*TaskReadScratch{absent, {}} {
		root, err := q.Open(context.Background())
		requireTaskScratchCode(t, err, TaskReadScratchInvalid)
		r, e := q.Close(context.Background(), taskScratchJoined())
		requireTaskScratchCode(t, e, TaskReadScratchInvalid)
		if root != (TaskReadScratchRoot{}) || r != (TaskReadScratchRetention{}) {
			t.Fatal("absent owner disclosed state")
		}
	}
}

func TestTaskReadScratchCPUUnopenedCloseIsTerminal(t *testing.T) {
	d := newTaskScratchDouble()
	q := newTaskReadScratch("/app/tmp", d)
	r, err := q.Close(context.Background(), taskScratchJoined())
	if err != nil || r != (TaskReadScratchRetention{Released: true}) || len(d.calls) != 0 {
		t.Fatal("unopened close performed work", r, err, d.calls)
	}
	_, err = q.Open(context.Background())
	requireTaskScratchCode(t, err, TaskReadScratchClosed)
}

func TestTaskReadScratchCPUDirectoryRules(t *testing.T) {
	m := func(uid, mode uint32) profile.Metadata {
		return profile.Metadata{Device: 7, Inode: 2, UID: uid, Mode: profile.DirectoryType | mode}
	}
	for _, test := range []struct {
		name            string
		meta            profile.Metadata
		ancestor, final bool
	}{
		{"private", m(501, 0700), true, true},
		{"readable", m(501, 0755), true, true},
		{"root-owned", m(0, 0755), true, false},
		{"root-sticky-shared", m(0, 01777), true, false},
		{"own-sticky", m(501, 01700), true, false},
		{"own-sticky-shared", m(501, 01777), false, false},
		{"foreign", m(502, 0700), false, false},
		{"group-write", m(501, 0720), false, false},
		{"setgid", m(501, 02700), false, false},
		{"setuid", m(501, 04700), false, false},
		{"owner-incomplete", m(501, 0600), true, false},
		{"no-device", profile.Metadata{Inode: 2, UID: 501, Mode: profile.DirectoryType | 0700}, false, false},
	} {
		if taskScratchDirectoryValid(test.meta, 501, false) != test.ancestor || taskScratchDirectoryValid(test.meta, 501, true) != test.final {
			t.Fatal("directory rule changed", test.name)
		}
	}
}

func TestTaskReadScratchCPUDescriptorAndIdentityBoundaries(t *testing.T) {
	for _, test := range []struct {
		name string
		code TaskReadScratchCode
		edit func(*taskScratchDouble)
	}{
		// The child must be a new directory, never an alias of its own parent.
		{"child-is-parent", TaskReadScratchRefused, func(d *taskScratchDouble) {
			d.onCall = func(op string) {
				if _, made := d.meta[3]; made && op == "statEntry" {
					d.meta[3] = d.meta[2]
				}
			}
		}},
		// The opened descriptor must be the entry that was just inspected.
		{"swapped-between-inspect-and-open", TaskReadScratchChanged, func(d *taskScratchDouble) {
			d.onCall = func(op string) {
				if op == "openParent" {
					m := d.meta[1]
					m.Inode = 40
					d.meta[1] = m
				}
			}
		}},
		{"negative-child-descriptor", TaskReadScratchRefused, func(d *taskScratchDouble) {
			d.entries[taskScratchEntry{0, "app"}] = -1
			d.meta[-1] = d.meta[1]
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := newTaskScratchDouble()
			test.edit(d)
			q := newTaskReadScratch("/app/tmp", d)
			root, err := q.Open(context.Background())
			requireTaskScratchCode(t, err, test.code)
			if root != (TaskReadScratchRoot{}) {
				t.Fatal("unqualified path returned")
			}
			_, _ = q.Close(context.Background(), taskScratchJoined())
			for _, fd := range d.closed {
				if fd < 0 {
					t.Fatal("closed a descriptor never opened", d.closed)
				}
			}
		})
	}
}

// A failed requalification is as sticky as a failed allocation: a namespace
// that looks right again never re-discloses the path.
func TestTaskReadScratchCPURequalificationFailureSticky(t *testing.T) {
	d := newTaskScratchDouble()
	q := newTaskReadScratch("/app/tmp", d)
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	original := d.paths[3]
	d.paths[3] = "/changed"
	_, err = q.Open(context.Background())
	requireTaskScratchCode(t, err, TaskReadScratchChanged)
	d.paths[3] = original
	calls := len(d.calls)
	again, e := q.Open(context.Background())
	if again != (TaskReadScratchRoot{}) || e != err || len(d.calls) != calls {
		t.Fatal("requalification failure retried", root, again, e)
	}
	r, e := q.Close(context.Background(), taskScratchJoined())
	requireTaskScratchCode(t, e, TaskReadScratchChanged)
	if !r.Released || r.Observation != TaskReadScratchChanged {
		t.Fatal(r)
	}
	requireTaskScratchCloses(t, d)
}
