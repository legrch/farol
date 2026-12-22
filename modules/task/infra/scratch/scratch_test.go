// These are deterministic in-memory ports: no files, native descriptors,
// application, provider, clock, or scratch allocation by the host OS.
package scratch

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

// These are deterministic in-memory ports: no files, native descriptors,
// application, provider, clock, or scratch allocation by the host OS.
type entry struct {
	parent int
	name   string
}

type double struct {
	meta           map[int]profile.Metadata
	entries        map[entry]int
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

func newDouble() *double {
	m := func(inode uint64, uid, mode uint32) profile.Metadata {
		return profile.Metadata{Device: 7, Inode: inode, UID: uid, Mode: profile.DirectoryType | mode}
	}
	return &double{
		meta:    map[int]profile.Metadata{0: m(1, 0, 0755), 1: m(2, 0, 0755), 2: m(3, 501, 0700)},
		entries: map[entry]int{{0, "app"}: 1, {1, "tmp"}: 2},
		parents: map[int]int{1: 0, 2: 1}, paths: map[int]string{0: "/", 1: "/app", 2: "/app/tmp"},
		closeErrors: map[int]bool{}, childName: "farol-codex-read-" + strings.Repeat("a", 32),
	}
}

func (d *double) call(op string) error {
	d.calls = append(d.calls, op)
	if d.onCall != nil {
		d.onCall(op)
	}
	if d.fail == op {
		return errors.New("CPU injected failure")
	}
	return nil
}

func (*double) Uid() uint32 { return 501 }

func (d *double) OpenRoot() (int, error) {
	if err := d.call("openRoot"); err != nil {
		return -1, err
	}
	d.opened = append(d.opened, 0)
	return 0, nil
}

func (d *double) OpenDirectory(p int, n string) (int, error) {
	op := "openParent"
	if p == 2 {
		op = "openChild"
	}
	if err := d.call(op); err != nil {
		return -1, err
	}
	fd, ok := d.entries[entry{p, n}]
	if !ok {
		return -1, errors.New("CPU absent")
	}
	d.opened = append(d.opened, fd)
	return fd, nil
}

func (d *double) Stat(fd int) (profile.Metadata, error) {
	err := d.call("stat")
	return d.meta[fd], err
}

func (d *double) StatRoot() (profile.Metadata, error) {
	err := d.call("statRoot")
	return d.meta[0], err
}

func (d *double) StatEntry(p int, n string) (profile.Metadata, error) {
	if err := d.call("statEntry"); err != nil {
		return profile.Metadata{}, err
	}
	var fd int
	var ok bool
	if n == ".." {
		fd, ok = d.parents[p]
	} else {
		fd, ok = d.entries[entry{p, n}]
	}
	if !ok {
		return profile.Metadata{}, errors.New("CPU absent")
	}
	return d.meta[fd], nil
}

func (d *double) PhysicalPath(fd int) (string, error) {
	err := d.call("physical")
	return d.paths[fd], err
}

func (d *double) Close(fd int) error {
	d.closed = append(d.closed, fd)
	if err := d.call("close"); err != nil {
		return err
	}
	if d.closeErrors[fd] {
		return errors.New("CPU unknown close")
	}
	return nil
}

func (d *double) Name() (string, error) { err := d.call("name"); return d.childName, err }

func (d *double) Mkdir(p int, n string) error {
	if err := d.call("mkdir"); err != nil {
		return err
	}
	key := entry{p, n}
	if _, ok := d.entries[key]; ok {
		return errors.New("CPU collision; never adopt")
	}
	d.meta[3] = profile.Metadata{Device: 7, Inode: 4, UID: 501, Mode: profile.DirectoryType | 0700}
	d.entries[key] = 3
	d.parents[3] = p
	d.paths[3] = d.paths[p] + "/" + n
	return nil
}

func (d *double) Empty(fd int) error {
	if err := d.call("empty"); err != nil {
		return err
	}
	if fd != 3 {
		return errors.New("CPU wrong pin")
	}
	if d.nonempty {
		return fail(NonEmpty)
	}
	return nil
}

func requireCode(t *testing.T, err error, code Code) {
	t.Helper()
	if !errors.Is(err, code) {
		t.Fatalf("expected %s, got %v", code, err)
	}
	var f *Failure
	if !errors.As(err, &f) || f.Retry() != "never" {
		t.Fatalf("missing nonretryable classification: %v", err)
	}
}

func bothJoined() Joined {
	return Joined{OriginalClientExit: true, ReadHandlersDrained: true}
}

func requireCloses(t *testing.T, d *double) {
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
	d := newDouble()
	q := NewWith("/app/tmp", d)
	if len(d.calls) != 0 {
		t.Fatal("construction performed I/O")
	}
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if root != (Root{Path: d.paths[3], Device: 7, Inode: 4, OwnerUID: 501, Mode: 0700}) {
		t.Fatalf("unexpected qualified root: %+v", root)
	}
	if held := q.Retention(); held.Child != root || !held.Qualified || held.Released || len(d.closed) != 0 {
		t.Fatal("open retention", held)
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
	retained, err := q.Close(context.Background(), bothJoined())
	if err != nil {
		t.Fatal(err)
	}
	if retained.Child != root || retained.Parent.Path != "/app/tmp" || retained.Parent.Inode != 3 || !retained.Created || !retained.Attempted || !retained.Qualified || !retained.Released || retained.Observation != "" {
		t.Fatalf("retention: %+v", retained)
	}
	requireCloses(t, d)
	calls := len(d.calls)
	if q.Retention() != retained || (&Resource{}).Retention() != (Retention{}) || (*Resource)(nil).Retention() != (Retention{}) || len(d.calls) != calls {
		t.Fatal("retention observation performed work or changed")
	}
	r2, e2 := copyOwner.Close(context.Background(), Joined{})
	if r2 != retained || e2 != err || len(d.calls) != calls {
		t.Fatal("close retried or changed")
	}
	zero, e := q.Open(context.Background())
	requireCode(t, e, Closed)
	if zero != (Root{}) {
		t.Fatal("closed path disclosed")
	}
	if _, ok := d.entries[entry{2, d.childName}]; !ok {
		t.Fatal("successful artifact lost")
	}
}

func TestTaskReadScratchCPUInvalidInputSticky(t *testing.T) {
	for _, path := range []string{"", "/", "relative", "/app/../tmp", "/app/tmp/", "/app/\x00tmp"} {
		t.Run(path, func(t *testing.T) {
			d := newDouble()
			q := NewWith(path, d)
			_, err := q.Open(context.Background())
			requireCode(t, err, Invalid)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != 0 {
				t.Fatal("invalid input retried")
			}
			r, e := q.Close(context.Background(), bothJoined())
			requireCode(t, e, Invalid)
			if !r.Released || r.Created {
				t.Fatal(r)
			}
		})
	}
	q := NewWith("/app/tmp", nil)
	_, err := q.Open(context.Background())
	requireCode(t, err, Unsupported)
}

func TestTaskReadScratchCPUMissingOwnerIsInvalid(t *testing.T) {
	var absent *Resource
	for _, q := range []*Resource{absent, {}} {
		root, err := q.Open(context.Background())
		requireCode(t, err, Invalid)
		r, e := q.Close(context.Background(), bothJoined())
		requireCode(t, e, Invalid)
		if root != (Root{}) || r != (Retention{}) {
			t.Fatal("absent owner disclosed state")
		}
	}
}
