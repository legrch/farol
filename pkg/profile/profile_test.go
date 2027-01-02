package profile

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// Every OS operation below is an in-memory double. These tests create no files,
// explicit goroutines, filesystem locks/claims or native descriptors, and never
// call Qualify. They do not qualify Darwin flags or real kernel races.
type profileEntry struct {
	parent int
	name   string
}
type profileDouble struct {
	metadata map[int]Metadata
	entries  map[profileEntry]int
	parents  map[int]int
	paths    map[int]string
	opened   []int
	closed   []int
	closeErr map[int]error
	openErr  map[int]error
	statErr  map[int]error
	onOpen   func(int)
	swap     map[profileEntry]int // entry replaced between its stat and its open
	again    []int                // descriptors of "." of a retained directory
}

// againFrom is above every descriptor of a process, so closing the file that
// Open returns over the double closes nothing real.
const againFrom = 1 << 20

var _ OS = (*profileDouble)(nil)

func newProfileDouble() (*profileDouble, Binding) {
	binding := Binding{
		ProfileID: "Selected/profile:One",
		Root:      "/profiles/selected",
		Device:    7,
		Inode:     3,
	}
	m := func(device, inode uint64, uid, mode uint32) Metadata {
		return Metadata{
			Device: device,
			Inode:  inode,
			UID:    uid,
			Mode:   DirectoryType | mode,
		}
	}
	return &profileDouble{
		metadata: map[int]Metadata{
			0: m(1, 1, 0, 0755),
			1: m(7, 2, 0, 0755),
			2: m(7, 3, 501, 0700),
			3: m(7, 4, 501, 0700),
			4: m(7, 5, 501, 0700),
			5: m(7, 6, 501, 0700),
		},
		entries: map[profileEntry]int{
			{0, "profiles"}: 1,
			{1, "selected"}: 2,
			{2, "computer"}: 3,
			{2, "chat"}:     4,
			{2, "task"}:     5,
		},
		parents: map[int]int{
			1: 0,
			2: 1,
			3: 2,
			4: 2,
			5: 2,
		},
		paths: map[int]string{
			0: "/",
			1: "/profiles",
			2: binding.Root,
			3: filepath.Join(binding.Root, "computer"),
			4: filepath.Join(binding.Root, "chat"),
			5: filepath.Join(binding.Root, "task"),
		},
		closeErr: map[int]error{},
		openErr:  map[int]error{},
		statErr:  map[int]error{},
	}, binding
}
func (*profileDouble) Uid() uint32 { return 501 }
func (d *profileDouble) OpenRoot() (int, error) {
	d.opened = append(d.opened, 0)
	return 0, nil
}
func (d *profileDouble) OpenDirectory(parent int, name string) (int, error) {
	if name == "." {
		fd := againFrom + parent
		if err := d.openErr[fd]; err != nil {
			return -1, err
		}
		if _, set := d.metadata[fd]; !set {
			d.metadata[fd] = d.metadata[parent]
		}
		d.again = append(d.again, fd)
		return fd, nil
	}
	fd, ok := d.entries[profileEntry{parent, name}]
	if !ok {
		return -1, Fail(Unavailable)
	}
	if to, swapped := d.swap[profileEntry{parent, name}]; swapped {
		d.entries[profileEntry{parent, name}] = to
		d.parents[to] = parent
		d.paths[to] = d.paths[fd]
		fd = to
	}
	if err := d.openErr[fd]; err != nil {
		return -1, err
	}
	d.opened = append(d.opened, fd)
	if d.onOpen != nil {
		d.onOpen(fd)
	}
	return fd, nil
}
func (d *profileDouble) Stat(fd int) (Metadata, error) {
	return d.metadata[fd], d.statErr[fd]
}
func (d *profileDouble) StatRoot() (Metadata, error) { return d.metadata[0], nil }
func (d *profileDouble) StatEntry(parent int, name string) (Metadata, error) {
	var fd int
	var ok bool
	if name == ".." {
		fd, ok = d.parents[parent]
	} else {
		fd, ok = d.entries[profileEntry{parent, name}]
	}
	if !ok {
		return Metadata{}, Fail(Unavailable)
	}
	return d.metadata[fd], nil
}
func (d *profileDouble) PhysicalPath(fd int) (string, error) { return d.paths[fd], nil }
func (d *profileDouble) Close(fd int) error {
	d.closed = append(d.closed, fd)
	return d.closeErr[fd]
}
func requireProfileFailure(t *testing.T, err error, code Code) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure == nil || failure.Code != code || !errors.Is(err, code) {
		t.Fatalf("expected %s; got %v", code, err)
	}
}
func requireExactProfileCleanup(t *testing.T, d *profileDouble) {
	t.Helper()
	want := append([]int(nil), d.opened...)
	for i, j := 0, len(want)-1; i < j; i, j = i+1, j-1 {
		want[i], want[j] = want[j], want[i]
	}
	if !reflect.DeepEqual(want, d.closed) {
		t.Fatalf("cleanup mismatch: opened %v; closed %v", d.opened, d.closed)
	}
}

func TestProfileQualifiedRootsAndSharedCleanup(t *testing.T) {
	d, binding := newProfileDouble()
	q, err := qualify(binding, d)
	if err != nil {
		t.Fatal(err)
	}
	alias := *q
	computer, chat, err := alias.Roots()
	wantComputer := Root{
		Path:      "/profiles/selected/computer",
		ProfileID: binding.ProfileID,
		Device:    7,
		Inode:     4,
		OwnerUID:  501,
		Mode:      0700,
	}
	wantChat := Root{
		Path:      "/profiles/selected/chat",
		ProfileID: binding.ProfileID,
		Device:    7,
		Inode:     5,
		OwnerUID:  501,
		Mode:      0700,
	}
	if err != nil || computer != wantComputer || chat != wantChat || len(d.closed) != 0 {
		t.Fatalf("roots/lifetime mismatch: %v %v %v", computer, chat, err)
	}
	taskRoot, err := alias.TaskRoot()
	wantTask := Root{
		Path:      "/profiles/selected/task",
		ProfileID: binding.ProfileID,
		Device:    7,
		Inode:     6,
		OwnerUID:  501,
		Mode:      0700,
	}
	if err != nil || taskRoot != wantTask || len(d.closed) != 0 {
		t.Fatalf("Task root/lifetime mismatch: %v %v", taskRoot, err)
	}
	taskRoot.Path = "/alternate"
	if again, err := q.TaskRoot(); err != nil || again != wantTask {
		t.Fatal("caller mutated retained Task root")
	}
	computer.Path = "/alternate"
	binding.Root = "/alternate"
	again, _, err := q.Roots()
	if err != nil || again != wantComputer {
		t.Fatal("caller mutated the retained binding")
	}
	if err := alias.Close(); err != nil {
		t.Fatal(err)
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	requireExactProfileCleanup(t, d)
	computer, chat, err = q.Roots()
	requireProfileFailure(t, err, Unavailable)
	if computer != (Root{}) || chat != (Root{}) {
		t.Fatal("closed qualification returned usable values")
	}
	taskRoot, err = alias.TaskRoot()
	requireProfileFailure(t, err, Unavailable)
	if taskRoot != (Root{}) {
		t.Fatal("closed qualification returned Task root")
	}
}

func TestProfileQualificationRefusesPhysicalMismatch(t *testing.T) {
	cases := []struct {
		name   string
		change func(*profileDouble, *Binding)
		code   Code
	}{
		{"root identity", func(d *profileDouble, b *Binding) { b.Inode++ }, Refused},
		{"root device", func(d *profileDouble, b *Binding) { b.Device++ }, Refused},
		{"root owner", func(d *profileDouble, b *Binding) { m := d.metadata[2]; m.UID++; d.metadata[2] = m }, Refused},
		{"root permissions", func(d *profileDouble, b *Binding) { m := d.metadata[2]; m.Mode |= 0050; d.metadata[2] = m }, Refused},
		{"special permissions", func(d *profileDouble, b *Binding) { m := d.metadata[3]; m.Mode |= 02000; d.metadata[3] = m }, Refused},
		{"shared ancestor", func(d *profileDouble, b *Binding) { m := d.metadata[1]; m.Mode |= 0002; d.metadata[1] = m }, Refused},
		{"foreign ancestor", func(d *profileDouble, b *Binding) { m := d.metadata[1]; m.UID = 502; d.metadata[1] = m }, Refused},
		{"component symlink", func(d *profileDouble, b *Binding) { m := d.metadata[1]; m.Mode = 0120755; d.metadata[1] = m }, Refused},
		{"child symlink", func(d *profileDouble, b *Binding) { m := d.metadata[3]; m.Mode = 0120700; d.metadata[3] = m }, Refused},
		{"child file", func(d *profileDouble, b *Binding) { m := d.metadata[4]; m.Mode = 0100700; d.metadata[4] = m }, Refused},
		{"foreign child", func(d *profileDouble, b *Binding) { m := d.metadata[4]; m.UID++; d.metadata[4] = m }, Refused},
		{"child permissions", func(d *profileDouble, b *Binding) { m := d.metadata[4]; m.Mode |= 0001; d.metadata[4] = m }, Refused},
		{"missing computer", func(d *profileDouble, b *Binding) { delete(d.entries, profileEntry{2, "computer"}) }, Unavailable},
		{"missing chat", func(d *profileDouble, b *Binding) { delete(d.entries, profileEntry{2, "chat"}) }, Unavailable},
		{"missing task", func(d *profileDouble, b *Binding) { delete(d.entries, profileEntry{2, "task"}) }, Unavailable},
		{"task symlink", func(d *profileDouble, b *Binding) { m := d.metadata[5]; m.Mode = 0120700; d.metadata[5] = m }, Refused},
		{"task file", func(d *profileDouble, b *Binding) { m := d.metadata[5]; m.Mode = 0100700; d.metadata[5] = m }, Refused},
		{"task owner", func(d *profileDouble, b *Binding) { m := d.metadata[5]; m.UID++; d.metadata[5] = m }, Refused},
		{"task permissions", func(d *profileDouble, b *Binding) { m := d.metadata[5]; m.Mode |= 0040; d.metadata[5] = m }, Refused},
		{"task device", func(d *profileDouble, b *Binding) { m := d.metadata[5]; m.Device++; d.metadata[5] = m }, Refused},
		{"task aliases root", func(d *profileDouble, b *Binding) { d.metadata[5] = d.metadata[2] }, Refused},
		{"task aliases computer", func(d *profileDouble, b *Binding) { d.metadata[5] = d.metadata[3] }, Refused},
		{"task aliases chat", func(d *profileDouble, b *Binding) { d.metadata[5] = d.metadata[4] }, Refused},

		{"different device", func(d *profileDouble, b *Binding) { m := d.metadata[3]; m.Device++; d.metadata[3] = m }, Refused},
		{"aliased children", func(d *profileDouble, b *Binding) { d.metadata[4] = d.metadata[3] }, Refused},
		{"different parent", func(d *profileDouble, b *Binding) { d.parents[3] = 1 }, Refused},
		{"case alias", func(d *profileDouble, b *Binding) { d.paths[2] = "/profiles/Selected" }, Refused},
		{"child path alias", func(d *profileDouble, b *Binding) { d.paths[3] = "/alternate/computer" }, Refused},
		{"open refused", func(d *profileDouble, b *Binding) { d.openErr[3] = Fail(Refused) }, Refused},
		{"unclassified boundary", func(d *profileDouble, b *Binding) { d.statErr[3] = errors.New("private raw diagnostic") }, Unavailable},
		{"open race", func(d *profileDouble, b *Binding) {
			d.onOpen = func(fd int) {
				if fd == 3 {
					m := d.metadata[3]
					m.Inode++
					d.metadata[3] = m
				}
			}
		}, Refused},
	}
	for _, tc := range cases {
		t.Log(tc.name)
		d, binding := newProfileDouble()
		tc.change(d, &binding)
		q, err := qualify(binding, d)
		if q != nil {
			t.Fatal("mismatch returned qualification")
		}
		requireProfileFailure(t, err, tc.code)
		requireExactProfileCleanup(t, d)
	}
}

func TestProfileContinuityFailureIsSticky(t *testing.T) {
	for _, kind := range []string{"named replacement", "permissions", "reparent", "physical path", "ancestor"} {
		t.Log(kind)
		d, binding := newProfileDouble()
		q, err := qualify(binding, d)
		if err != nil {
			t.Fatal(err)
		}
		original := d.metadata[3]
		switch kind {
		case "named replacement":
			d.metadata[9] = original
			d.entries[profileEntry{2, "computer"}] = 9
			m := d.metadata[9]
			m.Inode++
			d.metadata[9] = m
		case "permissions":
			m := original
			m.Mode |= 0004
			d.metadata[3] = m
		case "reparent":
			d.parents[3] = 1
		case "physical path":
			d.paths[3] = "/alternate/computer"
		case "ancestor":
			m := d.metadata[1]
			m.Inode++
			d.metadata[1] = m
		}
		computer, chat, first := q.Roots()
		requireProfileFailure(t, first, Refused)
		if computer != (Root{}) || chat != (Root{}) {
			t.Fatal("failed continuity returned roots")
		}
		fresh, _ := newProfileDouble()
		d.metadata, d.entries, d.parents, d.paths = fresh.metadata, fresh.entries, fresh.parents, fresh.paths
		_, _, next := q.Roots()
		if next != first {
			t.Fatal("failure allowed recovery/requalification")
		}
		if err := q.Close(); err != nil {
			t.Fatal(err)
		}
		requireExactProfileCleanup(t, d)
	}
}

func TestProfileCleanupUnknownNeverRetries(t *testing.T) {
	d, binding := newProfileDouble()
	q, err := qualify(binding, d)
	if err != nil {
		t.Fatal(err)
	}
	d.closeErr[3] = errors.New("close outcome unknown")
	first := q.Close()
	requireProfileFailure(t, first, CleanupUnknown)
	if q.Close() != first {
		t.Fatal("close failure was not retained")
	}
	requireExactProfileCleanup(t, d)
	d, binding = newProfileDouble()
	d.closeErr[0] = errors.New("close outcome unknown")
	binding.Inode++
	q, err = qualify(binding, d)
	if q != nil {
		t.Fatal("failed cleanup returned qualification")
	}
	requireProfileFailure(t, err, CleanupUnknown)
	requireExactProfileCleanup(t, d)
}

func TestProfileTaskContinuityAndCleanupAreSharedAndSticky(t *testing.T) {
	for _, kind := range []string{"named replacement", "permissions", "reparent", "physical path"} {
		t.Run(kind, func(t *testing.T) {
			d, binding := newProfileDouble()
			q, err := qualify(binding, d)
			if err != nil {
				t.Fatal(err)
			}
			original := d.metadata[5]
			switch kind {
			case "named replacement":
				m := original
				m.Inode++
				d.metadata[9] = m
				d.entries[profileEntry{2, "task"}] = 9
			case "permissions":
				m := original
				m.Mode |= 0004
				d.metadata[5] = m
			case "reparent":
				d.parents[5] = 1
			case "physical path":
				d.paths[5] = "/alternate/task"
			}
			root, first := q.TaskRoot()
			requireProfileFailure(t, first, Refused)
			if root != (Root{}) {
				t.Fatal("changed Task returned root")
			}
			fresh, _ := newProfileDouble()
			d.metadata, d.entries, d.parents, d.paths = fresh.metadata, fresh.entries, fresh.parents, fresh.paths
			if _, next := q.TaskRoot(); next != first {
				t.Fatal("Task failure recovered")
			}
			computer, chat, next := q.Roots()
			if next != first || computer != (Root{}) || chat != (Root{}) {
				t.Fatal("Roots bypassed shared Task fence")
			}
			if err := q.Close(); err != nil {
				t.Fatal(err)
			}
			requireExactProfileCleanup(t, d)
		})
	}
}

func TestProfileZeroValueRoots(t *testing.T) {
	for _, q := range []*Qualified{nil, {}} {
		computer, chat, err := q.Roots()
		requireProfileFailure(t, err, Unavailable)
		taskRoot, taskErr := q.TaskRoot()
		requireProfileFailure(t, taskErr, Unavailable)
		if taskRoot != (Root{}) {
			t.Fatal("zero value returned Task root")
		}
		if computer != (Root{}) || chat != (Root{}) || q.Close() != nil {
			t.Fatal("zero value created roots or cleanup authority")
		}
	}
}

func TestProfileRefusesAnInvalidNamedEntryBeforeOpeningIt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fd     int
		mutate func(*Metadata)
	}{
		{"ancestor writable", 1, func(m *Metadata) { m.Mode |= 0002 }},
		{"child symlink", 3, func(m *Metadata) { m.Mode = 0120700 }},
		{"task file", 5, func(m *Metadata) { m.Mode = 0100700 }},
		{"child permissions", 4, func(m *Metadata) { m.Mode |= 0001 }},
	} {
		d, binding := newProfileDouble()
		m := d.metadata[tc.fd]
		tc.mutate(&m)
		d.metadata[tc.fd] = m
		q, err := qualify(binding, d)
		if q != nil {
			t.Fatalf("%s: qualified", tc.name)
		}
		requireProfileFailure(t, err, Refused)
		for _, opened := range d.opened {
			if opened == tc.fd {
				t.Fatalf("%s: refused entry was opened", tc.name)
			}
		}
		requireExactProfileCleanup(t, d)
	}
}

func TestProfileRefusesAnEntryReplacedBetweenItsStatAndItsOpen(t *testing.T) {
	for _, tc := range []struct {
		name string
		fd   int
		key  profileEntry
	}{
		{"ancestor", 1, profileEntry{0, "profiles"}},
		{"profile root", 2, profileEntry{1, "selected"}},
		{"computer", 3, profileEntry{2, "computer"}},
		{"task", 5, profileEntry{2, "task"}},
	} {
		d, binding := newProfileDouble()
		replacement := d.metadata[tc.fd]
		replacement.Inode += 100
		d.metadata[9] = replacement
		d.swap = map[profileEntry]int{tc.key: 9}
		q, err := qualify(binding, d)
		if q != nil {
			t.Fatalf("%s: replaced entry qualified", tc.name)
		}
		requireProfileFailure(t, err, Refused)
		requireExactProfileCleanup(t, d)
	}
}

func TestProfileOpenReturnsADirectoryOfTheRetainedChain(t *testing.T) {
	d, binding := newProfileDouble()
	q, err := qualify(binding, d)
	if err != nil {
		t.Fatal(err)
	}
	for fd, path := range d.paths {
		file, err := q.Open(path)
		if err != nil || file.Fd() != uintptr(againFrom+fd) {
			t.Fatal(path, err)
		}
		// The double's descriptor is none of this process.
		_ = file.Close()
	}
	for _, path := range []string{"", "/alternate", binding.Root + "/", binding.Root + "/missing"} {
		file, err := q.Open(path)
		requireProfileFailure(t, err, Refused)
		if file != nil {
			t.Fatal(path, "outside the chain was opened")
		}
	}
	if len(d.closed) != 0 {
		t.Fatal("Open closed a retained descriptor", d.closed)
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	requireExactProfileCleanup(t, d)
	_, err = q.Open(binding.Root)
	requireProfileFailure(t, err, Unavailable)
	for _, zero := range []*Qualified{nil, {}} {
		_, err = zero.Open(binding.Root)
		requireProfileFailure(t, err, Unavailable)
	}
}

func TestProfileOpenRefusesAndClosesWhatItOpened(t *testing.T) {
	const again = againFrom + 2
	for _, tc := range []struct {
		name   string
		change func(*profileDouble)
		code   Code
		closed bool
	}{
		{"changed chain", func(d *profileDouble) { d.paths[1] = "/alternate" }, Refused, false},
		{"open refused", func(d *profileDouble) { d.openErr[again] = Fail(Refused) }, Refused, false},
		{"another inode", func(d *profileDouble) { m := d.metadata[2]; m.Inode += 100; d.metadata[again] = m }, Refused, true},
		{"another device", func(d *profileDouble) { m := d.metadata[2]; m.Device++; d.metadata[again] = m }, Refused, true},
		{"stat failed", func(d *profileDouble) { d.statErr[again] = errors.New("private raw diagnostic") }, Unavailable, true},
		{"close unknown", func(d *profileDouble) {
			d.statErr[again] = Fail(Refused)
			d.closeErr[again] = errors.New("close outcome unknown")
		}, CleanupUnknown, true},
	} {
		d, binding := newProfileDouble()
		q, err := qualify(binding, d)
		if err != nil {
			t.Fatal(err)
		}
		tc.change(d)
		file, err := q.Open(binding.Root)
		if file != nil {
			t.Fatal(tc.name, "returned a descriptor")
		}
		requireProfileFailure(t, err, tc.code)
		want := []int(nil)
		if tc.closed {
			want = []int{again}
		}
		if !slices.Equal(d.closed, want) {
			t.Fatal(tc.name, "closed", d.closed)
		}
		if err := q.Close(); err != nil {
			t.Fatal(tc.name, err)
		}
	}
}

func TestProfileOpenRemembersNoFailureOfItsOwn(t *testing.T) {
	d, binding := newProfileDouble()
	q, err := qualify(binding, d)
	if err != nil {
		t.Fatal(err)
	}
	d.statErr[1] = errors.New("interrupted")
	_, err = q.Open(binding.Root)
	requireProfileFailure(t, err, Unavailable)
	delete(d.statErr, 1)
	if _, _, err := q.Roots(); err != nil {
		t.Fatal(err)
	}
	if _, err := q.TaskRoot(); err != nil {
		t.Fatal(err)
	}
	// A failure that Roots remembered refuses Open.
	d.statErr[1] = errors.New("interrupted")
	_, _, first := q.Roots()
	requireProfileFailure(t, first, Unavailable)
	delete(d.statErr, 1)
	if _, err := q.Open(binding.Root); err != first {
		t.Fatal("Open went past a remembered failure", err)
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	requireExactProfileCleanup(t, d)
}
