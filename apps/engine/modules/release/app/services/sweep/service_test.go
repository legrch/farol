package sweep

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

var (
	digest  = strings.Repeat("a", 64)
	errDisk = errors.New("disk\nbroken")
)

// disk is a folder of updates whose answers a test sets. It writes down each step.
type disk struct {
	client.SweepRoot
	found   client.SweepFound
	open    error
	failing string
	busy    int // the call of Resting from which an update is open; 0 is none
	phase   string
	named   string
	users   [][]string

	rested int
	steps  []string
}

func (d *disk) step(name string) error {
	d.steps = append(d.steps, name)
	if name == d.failing {
		return errDisk
	}
	return nil
}

func (d *disk) Open(string) (client.SweepRoot, error) { return d, d.open }
func (d *disk) Close()                                {}
func (d *disk) Resting() (bool, error) {
	d.rested++
	return d.busy == 0 || d.rested < d.busy, d.step("rest")
}
func (d *disk) Settle(context.Context) (*client.SweepFound, error) {
	return &client.SweepFound{Images: slices.Clone(d.found.Images), Kept: d.found.Kept}, d.step("settle")
}
func (d *disk) Phase(sweep.Image) (string, error) { return d.phase, d.step("phase") }
func (d *disk) Configuration(context.Context, string) (string, error) {
	return d.named, d.step("configuration")
}
func (d *disk) Used(context.Context) ([]string, error) {
	err := d.step("used")
	if len(d.users) == 0 {
		return nil, err
	}
	now := d.users[0]
	d.users = d.users[1:]
	return now, err
}
func (d *disk) Prove(context.Context, sweep.Image) error { return d.step("prove") }
func (d *disk) Retire(image sweep.Image) (sweep.Image, error) {
	d.rename(image, ".spent-new")
	image.Retired = ".spent-new"
	return image, d.step("retire")
}
func (d *disk) Restore(image sweep.Image) error {
	d.rename(image, "")
	return d.step("restore")
}
func (d *disk) rename(image sweep.Image, retired string) {
	for at := range d.found.Images {
		if d.found.Images[at].Is == image.Is {
			d.found.Images[at].Retired = retired
		}
	}
}
func (d *disk) Remove(_ context.Context, image sweep.Image) error {
	if d.failing == "remove "+image.Folder {
		return d.step(d.failing)
	}
	d.found.Images = slices.DeleteFunc(d.found.Images, func(one sweep.Image) bool { return one.Folder == image.Folder && one.Name == image.Name })
	return d.step("remove " + image.Folder)
}

func bundle(folder string) sweep.Image {
	return sweep.Image{Folder: folder, Name: "previous.app", Phase: "completed", Is: delivery.Identity{Inode: folder}}
}

func begun(folder string) sweep.Image {
	image := bundle(folder)
	image.Retired = ".spent-old"
	return image
}

func own() sweep.Image { return sweep.Image{Folder: sweep.Captures, Name: digest, Build: "build"} }

func next(t *testing.T, s *Service, digest string) *NextResult {
	t.Helper()
	got, err := s.Next(t.Context(), NextCommand{Root: "/p", Codex: "/c", Build: "build", Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestACallRemovesOneImageAndAsksEverythingForIt(t *testing.T) {
	d := &disk{found: client.SweepFound{Images: []sweep.Image{bundle("one"), own(), bundle("two")}}, phase: "completed"}
	s := New(d)
	if got := next(t, s, ""); !got.More || !got.Digest || len(d.steps) != 2 {
		t.Fatal("it asks for the digest first", got, d.steps)
	}
	for _, step := range []struct {
		folder string
		more   bool
	}{{"one", true}, {"two", false}} {
		d.steps = nil
		got := next(t, s, digest)
		want := "rest settle prove used phase configuration rest retire used phase configuration rest remove " + step.folder
		if got.More != step.more || got.Digest || len(got.Kept) != 0 || strings.Join(d.steps, " ") != want {
			t.Error(got, d.steps)
		}
	}
	if got := next(t, s, digest); got.More || !slices.Equal(d.found.Images, []sweep.Image{own()}) {
		t.Error("the running image", got, d.found.Images)
	}
}

func TestNothingToRemoveAsksForNothing(t *testing.T) {
	unfinished := bundle("one")
	unfinished.Phase = "launch_requested"
	d := &disk{found: client.SweepFound{Images: []sweep.Image{own(), unfinished}}}
	if got := next(t, New(d), ""); got.More || got.Digest || strings.Join(d.steps, " ") != "rest settle" || !slices.Equal(got.Kept, []string{unfinished.Path() + ": an update is not over"}) {
		t.Error(got, d.steps)
	}
	d = &disk{busy: 1}
	if got := next(t, New(d), ""); got.More || got.Digest || !slices.Equal(got.Kept, []string{"every image: an update is not over"}) || strings.Join(d.steps, " ") != "rest" {
		t.Error("an update is open", got, d.steps)
	}
}

func TestARemovalThatHasBegunIsFinishedFirst(t *testing.T) {
	retired := own()
	retired.Retired = ".spent-old"
	d := &disk{found: client.SweepFound{Images: []sweep.Image{bundle("one"), retired}}, phase: "completed"}
	got := next(t, New(d), "")
	if want := "rest settle prove used configuration rest remove " + sweep.Captures; !got.More || got.Digest || strings.Join(d.steps, " ") != want {
		t.Error(got, d.steps)
	}
}

// Each answer that is not a clear yes keeps the image, and the next one is asked for.
func TestDoubtKeepsAnImageAndNoOther(t *testing.T) {
	path := []string{"/p/" + bundle("one").Path()}
	for name, test := range map[string]struct {
		set       func(*disk)
		why, last string
	}{
		"another content":     {func(d *disk) { d.failing = "prove" }, "disk, broken", "prove"},
		"no listing":          {func(d *disk) { d.failing = "used" }, "disk, broken", "used"},
		"in use":              {func(d *disk) { d.users = [][]string{path} }, "in use", "used"},
		"no journal":          {func(d *disk) { d.failing = "phase" }, "disk, broken", "phase"},
		"its journal changed": {func(d *disk) { d.phase = "prepared" }, "an update is not over", "phase"},
		"no configuration":    {func(d *disk) { d.failing = "configuration" }, "disk, broken", "configuration"},
		"named":               {func(d *disk) { d.named = "one" }, "in use", "configuration"},
		"an update began":     {func(d *disk) { d.busy = 2 }, "an update has begun", "rest"},
		"not retired":         {func(d *disk) { d.failing = "retire" }, "disk, broken", "retire"},
		"in use by then":      {func(d *disk) { d.users = [][]string{nil, path} }, "in use", "restore"},
		"an update by then":   {func(d *disk) { d.busy = 3 }, "an update has begun", "restore"},
		"not removed":         {func(d *disk) { d.failing = "remove one" }, "disk, broken", "remove one"},
	} {
		d := &disk{found: client.SweepFound{Images: []sweep.Image{bundle("one"), bundle("two")}}, phase: "completed"}
		test.set(d)
		s := New(d)
		got := next(t, s, digest)
		if want := []string{bundle("one").Path() + ": " + test.why}; !got.More || !slices.Equal(got.Kept, want) || d.steps[len(d.steps)-1] != test.last {
			t.Errorf("%s: %+v %v", name, got, d.steps)
		}
		again := next(t, s, digest)
		if slices.ContainsFunc(again.Kept, func(line string) bool { return strings.Contains(line, "/one/") }) || again.More {
			t.Errorf("%s: the same image again: %+v", name, again)
		}
	}
}

// Only one of them is the running build's, and what they say does not tell which.
func TestTwoCapturesOfTheRunningBuildAskForTheDigest(t *testing.T) {
	copied := own()
	copied.Name, copied.Is = strings.Repeat("b", 64), delivery.Identity{Inode: "copied"}
	d := &disk{found: client.SweepFound{Images: []sweep.Image{copied, own()}}}
	s := New(d)
	if got := next(t, s, ""); !got.More || !got.Digest {
		t.Fatal(got)
	}
	if got := next(t, s, digest); got.More || len(got.Kept) != 0 || !slices.Equal(d.found.Images, []sweep.Image{own()}) {
		t.Error(got, d.found.Images)
	}
}

func TestAReasonIsSaidOnce(t *testing.T) {
	d := &disk{found: client.SweepFound{Images: []sweep.Image{begun("one"), begun("two")}, Kept: []string{"three: unreadable"}}, phase: "completed"}
	s := New(d)
	if got := next(t, s, ""); !slices.Equal(got.Kept, []string{"three: unreadable"}) {
		t.Error(got)
	}
	if got := next(t, s, ""); len(got.Kept) != 0 {
		t.Error(got)
	}
}

func TestUnreadableRecordsAndABrokenDisk(t *testing.T) {
	if got := next(t, New(&disk{failing: "rest"}), ""); got.More || !slices.Equal(got.Kept, []string{"the update records cannot be read: disk, broken"}) {
		t.Error(got)
	}
	for _, d := range []*disk{{open: errDisk}, {failing: "settle"}} {
		if got, err := New(d).Next(t.Context(), NextCommand{}); got != nil || !errors.Is(err, errDisk) {
			t.Error(got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := &disk{found: client.SweepFound{Images: []sweep.Image{begun("one")}}, phase: "completed", failing: "prove"}
	if got, err := New(d).Next(ctx, NextCommand{}); got != nil || !errors.Is(err, context.Canceled) {
		t.Error("the core ends", got, err)
	}
}
