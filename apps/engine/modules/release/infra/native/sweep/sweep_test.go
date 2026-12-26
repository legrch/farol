//go:build darwin || linux

package sweep

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
)

var (
	runs     = strings.Repeat("b", 64)
	running  = content(runs)
	earlier  = content("old")
	newer    = content("new")
	one, two = strings.Repeat("1", 32), strings.Repeat("2", 32)

	errDead = errors.New("the process is dead")
)

const note = "the owner's note"

// home is a disposable profile, the disk below it and what processes hold.
type home struct {
	*testing.T
	profile, root, codex string
	system               system
	used                 []string
	// asked is how often the processes were listed.
	asked int
}

// newHome is a profile whose running build has its capture and settings.
func newHome(t *testing.T) *home {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &home{T: t, profile: filepath.Join(base, "profile"), codex: filepath.Join(base, ".codex/config.toml")}
	h.root, h.system = filepath.Join(h.profile, sweep.Root), New().system
	h.system.used = func(context.Context, string) ([]string, error) { h.asked++; return h.used, nil }
	h.write("farol-state/config.json", "{}")
	h.capture(running, runs)
	return h
}

func (h *home) check(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

func (h *home) at(parts ...string) string {
	return filepath.Join(append([]string{h.root}, parts...)...)
}

func (h *home) write(name, text string) {
	h.Helper()
	file := filepath.Join(h.profile, name)
	h.check(os.MkdirAll(filepath.Dir(file), 0o700))
	h.check(os.WriteFile(file, []byte(text), 0o600))
}

func (h *home) bundle(at, build string) {
	h.Helper()
	h.check(lay(h.at(at), build))
}

// entries is how many a bundle has.
const entries = 7

// lay makes an application of that build.
func lay(at, build string) error {
	resources := filepath.Join(at, "Contents/Resources/app")
	return errors.Join(
		os.MkdirAll(resources, 0o700),
		os.WriteFile(filepath.Join(at, "Contents/executable"), []byte("executable"), 0o600),
		os.WriteFile(filepath.Join(at, "Contents/Info.plist"), []byte("plist"), 0o600),
		os.WriteFile(filepath.Join(resources, identity), []byte(`{"product":"Farol","buildId":"`+build+`"}`), 0o600),
		os.Symlink("executable", filepath.Join(at, "Contents/link")),
	)
}

// content is the digest of an application of that build.
func content(build string) string {
	folder, err := os.MkdirTemp("", "sweep")
	if err == nil {
		err = lay(folder, build)
	}
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	return digest(folder)
}

// digest is the farol.tree-digest/v2 of a folder.
func digest(folder string) string {
	sum := sha256.New()
	sum.Write([]byte("farol.tree-digest/v2\x00"))
	text := func(value string) {
		sum.Write(binary.BigEndian.AppendUint32(nil, uint32(len(value))))
		sum.Write([]byte(value))
	}
	if err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == folder {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		kind, link, bytes := byte('d'), "", []byte(nil)
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			kind = 'l'
			link, err = os.Readlink(path)
		case info.Mode().IsRegular():
			kind = 'f'
			bytes, err = os.ReadFile(path)
		}
		text(strings.TrimPrefix(path, folder+"/"))
		sum.Write([]byte{kind})
		sum.Write(binary.BigEndian.AppendUint32(nil, uint32(info.Mode().Perm())))
		switch kind {
		case 'l':
			text(link)
		case 'f':
			one := sha256.Sum256(bytes)
			sum.Write(one[:])
		}
		return err
	}); err != nil {
		panic(err)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (h *home) capture(digest, build string) {
	h.Helper()
	h.bundle(filepath.Join(sweep.Captures, digest, application), build)
}

func (h *home) journal(id, phase string) {
	h.Helper()
	h.record(id, phase, earlier)
}

// record writes the journal of an update from that content.
func (h *home) record(id, phase, source string) {
	h.Helper()
	build := func(digest string) string {
		return `{"digest":"` + digest + `","version":"1","buildId":"` + runs + `"}`
	}
	h.write(filepath.Join(sweep.Root, id, "journal.json"),
		`{"schema":"farol.installed-update-journal/1","operationId":"`+id+`","source":`+build(source)+`,"target":`+build(newer)+`,"phase":"`+phase+`"}`)
}

func (h *home) operation(id string, bundles ...string) {
	h.Helper()
	h.journal(id, "completed")
	for _, name := range bundles {
		if name == "previous.app" {
			h.bundle(filepath.Join(id, name), "old")
		} else {
			h.bundle(filepath.Join(id, name), "new")
		}
	}
}

// note is a folder of the owner's.
func (h *home) note(at string) {
	h.Helper()
	h.check(os.MkdirAll(at, 0o700))
	h.check(os.WriteFile(filepath.Join(at, "note"), []byte(note), 0o600))
}

// notes are the notes that are still somewhere, by their folder.
func (h *home) notes() []string {
	h.Helper()
	var found []string
	h.check(filepath.WalkDir(filepath.Dir(h.profile), func(path string, _ fs.DirEntry, err error) error {
		if data, read := os.ReadFile(path); read == nil && string(data) == note {
			found = append(found, filepath.Dir(path))
		}
		return err
	}))
	return found
}

// images is all that is left of images and of their removal. A record that was never
// whole is no part of either, and stays.
func (h *home) images() []string {
	h.Helper()
	var left []string
	for _, folder := range []string{one, two, sweep.Captures} {
		entries, err := os.ReadDir(h.at(folder))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		h.check(err)
		for _, entry := range entries {
			if name := entry.Name(); name != "journal.json" && name != "note" && !strings.HasSuffix(name, draft) {
				left = append(left, folder+"/"+name)
			}
		}
	}
	return left
}

// start is one start of Farol: the calls a desktop makes for it, with the digest
// of the running build once it is asked for.
func (h *home) start(digest string) []string {
	h.Helper()
	sweeper := service.New(Disk{h.system})
	command := service.NextCommand{Root: h.root, Codex: h.codex, Build: runs}
	var kept []string
	for range 50 {
		swept, err := sweeper.Next(h.Context(), command)
		if err != nil {
			return append(kept, err.Error())
		}
		kept = append(kept, swept.Kept...)
		if swept.Digest {
			command.Digest = digest
		}
		if !swept.More {
			return kept
		}
	}
	h.Fatal("a start asks for ever")
	return nil
}

func (h *home) wantImages(want ...string) {
	h.Helper()
	want = append(want, sweep.Captures+"/"+running)
	slices.Sort(want)
	got := h.images()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		h.Errorf("left %v, want %v", got, want)
	}
}

// healthy is the disk again after a process that died.
func (h *home) healthy() {
	used := h.system.used
	h.system = New().system
	h.system.used = used
}

// dying makes the process die before its change number at. died says whether it did.
func (h *home) dying(at int) (died func() bool) {
	real, changes := h.system, 0
	dead := func() bool { changes++; return changes > at }
	h.system.create = func(dir int, name string) (*os.File, error) {
		if dead() {
			return nil, errDead
		}
		return real.create(dir, name)
	}
	h.system.move = func(dir int, from, to string) error {
		if dead() {
			return errDead
		}
		return real.move(dir, from, to)
	}
	h.system.unlink = func(dir int, name string, flags int) error {
		if dead() {
			return errDead
		}
		return real.unlink(dir, name, flags)
	}
	h.system.sync = func(file *os.File) error {
		if dead() {
			return errDead
		}
		return real.sync(file)
	}
	return func() bool { return changes > at }
}

// said is whether a reason was told of an image.
func said(kept []string, image string, why error) bool {
	return slices.ContainsFunc(kept, func(line string) bool { return strings.Contains(line, image) && strings.Contains(line, why.Error()) })
}

func TestNothingOfAnEarlierVersionStays(t *testing.T) {
	h := newHome(t)
	// What 0.5.24 to 0.5.34 left.
	h.operation(one, "previous.app", "launch-Farol.app")
	h.operation(two, "failed.app", "staged.app")
	h.journal(two, "rolled_back")
	h.capture(earlier, "old")
	h.capture(newer, "new")
	if kept := h.start(running); len(kept) != 0 {
		t.Error(kept)
	}
	h.wantImages()
	for _, record := range []string{one, two} {
		if _, err := os.Stat(h.at(record, "journal.json")); err != nil {
			t.Error("a record is gone", err)
		}
	}
	if _, err := os.Stat(h.at(sweep.Captures, running, application, "Contents/executable")); err != nil {
		t.Error(err)
	}
}

func TestAStartWithNothingToRemoveMeasuresNothing(t *testing.T) {
	h := newHome(t)
	swept, err := service.New(Disk{h.system}).Next(t.Context(), service.NextCommand{Root: h.root, Codex: h.codex, Build: runs})
	if err != nil || swept.More || swept.Digest || len(swept.Kept) != 0 || h.asked != 0 {
		t.Error(swept, err, h.asked)
	}
}

// Whatever step a process dies at, the next start removes the rest and nothing else.
func TestDeathAtEveryStep(t *testing.T) {
	for at := 0; ; at++ {
		h := newHome(t)
		h.operation(one, "previous.app")
		h.capture(earlier, "old")
		h.note(h.at(one, "outside"))
		died := h.dying(at)
		h.start(running)
		if !died() {
			if at < 20 {
				t.Fatal("too few steps", at)
			}
			h.wantImages(one + "/outside")
			return
		}
		h.healthy()
		kept := slices.DeleteFunc(h.start(running), func(line string) bool { return strings.HasSuffix(line, draft+": "+errNoIntent.Error()) })
		if len(kept) != 0 {
			t.Error(at, kept)
		}
		h.wantImages(one + "/outside")
		if len(h.notes()) != 1 {
			t.Fatal(at, "the note is gone")
		}
	}
}

// The owner's folder takes the name between the last look and the rename.
func TestAnotherFolderInThePlaceOfTheImageStays(t *testing.T) {
	for name, dies := range map[string]bool{"the process lives": false, "the process dies after the rename": true} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			h.operation(two, "previous.app")
			move, unlink, moved := h.system.move, h.system.unlink, false
			h.system.move = func(dir int, from, to string) error {
				if from == "previous.app" && !moved {
					moved = true
					h.check(os.Rename(h.at(one, "previous.app"), filepath.Join(h.profile, "aside")))
					h.note(h.at(one, "previous.app"))
				} else if dies && moved {
					return errDead
				}
				return move(dir, from, to)
			}
			if dies {
				h.system.unlink = func(int, string, int) error { return errDead }
			}
			h.start(running)
			h.system.move, h.system.unlink = move, unlink
			kept := h.start(running)
			notes := h.notes()
			if len(notes) != 1 {
				t.Fatal("the note is gone")
			}
			if dies {
				// It stays under the name it was given, and the record allows nothing.
				if base := filepath.Base(notes[0]); !strings.HasPrefix(base, sweep.Prefix) || !said(kept, base, errIntent) {
					t.Error(notes, kept)
				}
			}
			if !dies && !said(kept, one+"/previous.app", errContent) {
				t.Error(kept)
			}
			// Nothing else waits for it.
			if _, err := os.Stat(h.at(two, "previous.app")); !errors.Is(err, fs.ErrNotExist) {
				t.Error("the other image stays", err)
			}
		})
	}
}

// The folder that has the image is exchanged, for another one or for a link.
func TestWhatTakesThePlaceOfTheParentStays(t *testing.T) {
	for _, step := range []string{"before the last look", "before the rename", "in the removal"} {
		for _, link := range []bool{false, true} {
			t.Run(step, func(t *testing.T) {
				h := newHome(t)
				h.operation(one, "previous.app")
				outside := filepath.Join(filepath.Dir(h.profile), "outside")
				exchanged := false
				exchange := func() {
					if exchanged {
						return
					}
					exchanged = true
					h.check(os.Rename(h.at(one), h.at("moved")))
					if link {
						h.note(filepath.Join(outside, "previous.app"))
						h.check(os.Symlink(outside, h.at(one)))
					} else {
						h.note(h.at(one, "previous.app"))
					}
				}
				real := h.system
				switch step {
				case "before the last look":
					h.system.used = func(context.Context, string) ([]string, error) { exchange(); return nil, nil }
				case "before the rename":
					h.system.move = func(dir int, from, to string) error {
						if from == "previous.app" {
							exchange()
						}
						return real.move(dir, from, to)
					}
				default:
					h.system.unlink = func(dir int, name string, flags int) error { exchange(); return real.unlink(dir, name, flags) }
				}
				h.start(running)
				h.system = real
				h.start(running)
				if !exchanged || len(h.notes()) != 1 {
					t.Fatal("the note is gone", exchanged)
				}
			})
		}
	}
}

// The folder that has the image, or that of updates, moves away while the image is
// removed. What was opened in it moves along.
func TestWhatIsMovedOutsideInTheRemovalStays(t *testing.T) {
	for name, folder := range map[string]string{"an operation": one, "the captures": sweep.Captures, "the folder of updates": ""} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one)
			if folder == sweep.Captures {
				h.capture(earlier, "old")
			} else {
				h.bundle(filepath.Join(one, "previous.app"), "old")
			}
			outside, real := filepath.Join(filepath.Dir(h.profile), "outside"), h.system
			h.system.unlink = func(dir int, name string, flags int) error {
				if _, err := os.Stat(outside); err != nil {
					h.check(os.Rename(h.at(folder), outside))
				}
				return real.unlink(dir, name, flags)
			}
			kept := h.start(running)
			if len(kept) != 1 || !said(kept, sweep.Prefix, errChanged) && !said(kept, "previous.app", errChanged) && !said(kept, earlier, errChanged) {
				t.Error(kept)
			}
			at := outside
			if folder == "" {
				at = filepath.Join(outside, one)
			}
			left, records := 0, 0
			h.check(filepath.WalkDir(at, func(path string, _ fs.DirEntry, err error) error {
				below := strings.TrimPrefix(path, at+"/"+sweep.Prefix)
				if below != path && strings.Contains(below, "/"+"Contents") {
					left++
				} else if below != path && strings.HasSuffix(below, intentSuffix) {
					records++
				}
				return err
			}))
			if left != entries-1 || records != 1 {
				t.Error("left", left, "records", records)
			}
		})
	}
}

func TestAnotherVolumeIsNeverEntered(t *testing.T) {
	image := filepath.Join(one, "previous.app")
	for _, mount := range []string{one, image, filepath.Join(image, "Contents/Resources"), filepath.Join(image, "Contents/executable"), sweep.Captures} {
		t.Run(filepath.Base(mount), func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			h.capture(earlier, "old")
			h.mount(h.at(mount))
			kept := h.start(running)
			if !said(kept, strings.Split(mount, "/")[0], errVolume) {
				t.Error(kept)
			}
			if mount == sweep.Captures {
				h.wantImages(sweep.Captures + "/" + earlier)
			} else {
				h.wantImages(image)
			}
		})
	}
	t.Run("in an image that is half removed", func(t *testing.T) {
		h := newHome(t)
		h.operation(one, "previous.app")
		h.system.unlink = func(int, string, int) error { return errDead }
		h.start(running)
		h.healthy()
		h.mount(filepath.Join(h.retired(one), "Contents/Resources"))
		kept := h.start(running)
		if !said(kept, sweep.Prefix, errVolume) || len(h.images()) != 3 {
			t.Error(kept, h.images())
		}
	})
}

// mount makes one entry be on another disk.
func (h *home) mount(at string) {
	h.Helper()
	mounted, _, _, err := deliveryrepo.Metadata(unix.AT_FDCWD, at)
	h.check(err)
	h.system.entry = func(dir int, name string) (delivery.Identity, uint32, uint32, error) {
		is, mode, uid, err := deliveryrepo.Metadata(dir, name)
		if err == nil && is == mounted {
			is.Device += "1"
		}
		return is, mode, uid, err
	}
}

// retired is the image in the folder whose removal has begun.
func (h *home) retired(folder string) string {
	h.Helper()
	for _, name := range h.images() {
		if at := strings.TrimPrefix(name, folder+"/"); strings.HasPrefix(at, sweep.Prefix) && !strings.HasSuffix(at, intentSuffix) {
			return h.at(folder, at)
		}
	}
	h.Fatal("nothing is retired in", folder)
	return ""
}

// What lets an image go is asked for each one again.
func TestWhatAppearsInTheFirstRemovalSavesTheSecond(t *testing.T) {
	second := two + "/previous.app"
	for name, appear := range map[string]func(*home){
		"a reference":  func(h *home) { h.write("farol-state/config.json", `{"command":"`+h.at(second)+`"}`) },
		"a process":    func(h *home) { h.used = []string{h.at(second, "Contents/executable")} },
		"its journal":  func(h *home) { h.journal(two, "launch_requested") },
		"a restore":    func(h *home) { h.write(sweep.Root+"/restore-pending.json", "{}") },
		"a download":   func(h *home) { h.write(sweep.Root+"/download-pending.json", "{}") },
		"an installer": func(h *home) { h.write("farol-state/installed-replacement.pending", "") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			h.operation(two, "previous.app")
			unlink, appeared := h.system.unlink, false
			h.system.unlink = func(dir int, name string, flags int) error {
				if !appeared {
					appeared = true
					appear(h)
				}
				return unlink(dir, name, flags)
			}
			h.start(running)
			h.wantImages(second)
		})
	}
}

// A process that began between the question and the rename has the image.
func TestAnImageInUseAfterTheRenameGetsItsNameBack(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	h.system.used = func(context.Context, string) ([]string, error) {
		if h.asked++; h.asked == 1 {
			return nil, nil
		}
		return []string{h.at(one, "previous.app/Contents/executable")}, nil
	}
	if kept := h.start(running); len(kept) != 1 || !strings.HasSuffix(kept[0], "previous.app: in use") {
		t.Error(kept)
	}
	h.wantImages(one + "/previous.app")
}

// The same build was installed again after the removal of its capture had begun.
func TestARetiredCopyOfTheRunningBuildIsFinished(t *testing.T) {
	h := newHome(t)
	h.capture(earlier, "old")
	h.system.unlink = func(int, string, int) error { return errDead }
	h.start(running)
	h.healthy()
	h.retired(sweep.Captures)
	h.check(os.RemoveAll(h.at(sweep.Captures, running)))
	h.capture(earlier, runs)
	h.write("farol-state/config.json", h.at(sweep.Captures, earlier))
	h.used = []string{h.at(sweep.Captures, earlier, application)}
	if kept := h.start(earlier); len(kept) != 0 {
		t.Error(kept)
	}
	if got := h.images(); !slices.Equal(got, []string{sweep.Captures + "/" + earlier}) {
		t.Error(got)
	}
}

func TestAMissingFolderOfUpdatesIsAnError(t *testing.T) {
	h := newHome(t)
	h.check(os.RemoveAll(h.root))
	if _, err := New().Open(h.root); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	h.check(os.Symlink(h.profile, h.root))
	if _, err := New().Open(h.root); err == nil {
		t.Error("a link was followed")
	}
}

// On such a disk another folder may have been given the inode since.
func TestADiskThatDoesNotSayWhenAFolderWasMadeKeepsIt(t *testing.T) {
	for _, half := range []bool{false, true} {
		for _, of := range []string{"", "previous.app"} {
			h := newHome(t)
			h.operation(one, "previous.app")
			if half {
				h.system.unlink = func(int, string, int) error { return errDead }
				h.start(running)
				h.healthy()
				if of != "" {
					of = filepath.Base(h.retired(one))
				}
			}
			unborn, _, _, err := deliveryrepo.Metadata(unix.AT_FDCWD, h.at(one, of))
			h.check(err)
			h.system.entry = func(dir int, name string) (delivery.Identity, uint32, uint32, error) {
				is, mode, uid, err := deliveryrepo.Metadata(dir, name)
				if is == unborn {
					is.Birth = "0"
				}
				return is, mode, uid, err
			}
			before := h.images()
			if kept := h.start(running); !said(kept, one, errBirth) || !slices.Equal(h.images(), before) {
				t.Error(half, of, kept, h.images())
			}
		}
	}
}

// Nothing goes once the desktop gave up, and a hanging listing ends with it.
func TestAListingThatHangsEndsWithTheCall(t *testing.T) {
	for _, hangs := range []int{1, 2} {
		h := newHome(t)
		h.operation(one, "previous.app")
		ctx, cancel := context.WithCancel(t.Context())
		h.system.used = func(ctx context.Context, _ string) ([]string, error) {
			if h.asked++; h.asked == hangs {
				cancel()
				<-ctx.Done()
			}
			return nil, ctx.Err()
		}
		swept, err := service.New(Disk{h.system}).Next(ctx, service.NextCommand{Root: h.root, Codex: h.codex, Build: runs, Digest: running})
		if swept != nil || !errors.Is(err, context.Canceled) {
			t.Error(swept, err)
		}
		h.wantImages(one + "/previous.app")
	}
}
