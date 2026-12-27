//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

const retiredID = "0123456789abcdef0123456789abcdef"

// cutOff is a folder in which a step on a record is cut off, with what the records
// of it said before.
type cutOff struct {
	*settleMachine
	root                     string
	pending, offer, previous string
	receipt                  string
	// removed counts each successful removal of a folder or of what is in one.
	removed map[string]int
}

// disk forgets no removal, and does not wait for the platters.
func (c *cutOff) disk() *Repo {
	r := New()
	whole := r.system
	r.system.sync = func(*os.File) error { return nil }
	r.system.unlink = func(at int, name string, flags int) error {
		var in unix.Stat_t
		if err := unix.Fstat(at, &in); err != nil {
			return err
		}
		err := whole.unlink(at, name, flags)
		if err == nil && flags == unix.AT_REMOVEDIR {
			c.removed[fmt.Sprint(in.Dev, in.Ino, name)]++
		}
		return err
	}
	r.system.clear = func(held *os.Root, name string) error {
		itself, err := held.Open(".")
		if err != nil {
			return err
		}
		defer func() { _ = itself.Close() }()
		var in unix.Stat_t
		if err := unix.Fstat(int(itself.Fd()), &in); err != nil {
			return err
		}
		if err = whole.clear(held, name); err == nil {
			c.removed[fmt.Sprint(in.Dev, in.Ino, name)]++
		}
		return err
	}
	return r
}

func (c *cutOff) once(t *testing.T) {
	t.Helper()
	for what, times := range c.removed {
		if times != 1 {
			t.Errorf("%s was removed %d times", what, times)
		}
	}
}

func (c *cutOff) put(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.root, name), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ends is what there is of a record, empty for none.
func (c *cutOff) ends(t *testing.T, name string) string {
	t.Helper()
	data, _, err := New().read(c.root, name)
	if err != nil {
		t.Fatal(name, err)
	}
	return string(data)
}

const zip = "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip"

var archived, earlierArchived = strings.Repeat("a", 100), strings.Repeat("b", 100)

// newCutOff has a new download whose archive is whole, and an earlier one.
func newCutOff(t *testing.T, table settleTable) *cutOff {
	t.Helper()
	parts := maps.Clone(table.parts)
	parts["<producer>"] = fmt.Appendf(nil, `{"pid":%d,"processStart":"Mon Nov 30 10:00:00 2026"}`, os.Getppid())
	table.parts = parts
	folder := newSettleFolder(t, table, settleRow{})
	folder.words["<archiveDigest>"] = digestOf([]byte(archived))
	c := &cutOff{settleMachine: newSettleMachine(settleRow{}, folder), root: folder.root, removed: map[string]int{}}
	c.producer = int64(os.Getppid())
	if err := os.Remove(filepath.Join(folder.path("download/"), "part")); err != nil {
		t.Fatal(err)
	}
	for id, whole := range map[string]string{downloadID: archived, earlierID: earlierArchived} {
		at := filepath.Join(c.root, delivery.FolderPrefix+id, "github-updates")
		if err := errors.Join(os.MkdirAll(at, 0o700), os.WriteFile(filepath.Join(at, zip), []byte(whole), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	c.pending = string(folder.text(t, "download, verifying", ""))
	c.offer = string(folder.text(t, "ready", ""))
	target, _ := settleBuild("target")
	c.previous = strings.NewReplacer(downloadID, earlierID, digestOf([]byte(archived)), digestOf([]byte(earlierArchived)),
		target.BuildID, folder.words["<earlierBuildId>"], target.Digest, folder.words["<earlierDigest>"]).Replace(c.offer)
	c.put(t, intentFile, c.pending)
	return c
}

func (c *cutOff) stage() string { return filepath.Join(c.root, delivery.FolderPrefix+downloadID) }

func (c *cutOff) open(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func (c *cutOff) empty(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.stage(), "github-updates", zip), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

const unsettled = string(delivery.StagingUnknown)

// cutSteps are the commands that retire or exchange a record beside a start. Each
// says what a folder must be after a later start, however far the command came.
var cutSteps = []struct {
	name    string
	prepare func(*testing.T, *cutOff)
	run     func(*testing.T, *cutOff, *Repo) error
	ended   func(*testing.T, *cutOff, string)
}{
	{"replace an offer", func(t *testing.T, c *cutOff) {
		c.put(t, readyFile, c.previous)
		c.put(t, readyFile+"."+retiredID[:24], c.offer)
	}, func(t *testing.T, c *cutOff, r *Repo) error {
		return r.publishLocal(t.Context(), c.root, c.open(t, c.root), readyFile+"."+retiredID[:24], digestOf([]byte(c.offer)), digestOf([]byte(c.pending)), digestOf([]byte(c.previous)))
	}, func(t *testing.T, c *cutOff, answer string) {
		if answer != "ready" || c.ends(t, intentFile) != "" {
			t.Error(answer, c.ends(t, intentFile))
		}
		kept := map[string]string{earlierID: earlierArchived}
		switch c.ends(t, readyFile) {
		case c.offer:
			kept[downloadID] = archived
			if len(c.removed) != 0 {
				t.Error("a folder was removed")
			}
		case c.previous:
			// The new offer was never published: its download is over.
			if _, err := os.Lstat(c.stage()); !errors.Is(err, fs.ErrNotExist) {
				t.Error("the folder stays", err)
			}
		default:
			t.Error("another offer")
		}
		for id, whole := range kept {
			if content(t, filepath.Join(c.root, delivery.FolderPrefix+id, "github-updates"), zip) != whole {
				t.Error("an archive changed")
			}
		}
	}},
	{"retire an interrupted download", func(t *testing.T, c *cutOff) {
		if err := os.RemoveAll(c.stage()); err != nil {
			t.Fatal(err)
		}
		intent, err := New().Pending(c.root)
		if err != nil {
			t.Fatal(err)
		}
		if err := New().Interrupt(c.root, *intent, startedNow.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		c.receipt = content(t, c.root, interruptedFile)
	}, func(t *testing.T, c *cutOff, r *Repo) error {
		return r.retireInterrupted(t.Context(), c.root, c.open(t, c.root), digestOf([]byte(c.pending)), digestOf([]byte(c.receipt)))
	}, func(t *testing.T, c *cutOff, answer string) {
		if answer != "idle" && answer != "UPDATE_DOWNLOAD_INTERRUPTED" || c.ends(t, intentFile) != "" || c.ends(t, interruptedFile) != c.receipt || len(c.removed) != 0 {
			t.Error(answer, c.removed)
		}
	}},
	{"retire an empty download", func(t *testing.T, c *cutOff) { c.empty(t) }, retireEmpty, func(t *testing.T, c *cutOff, answer string) {
		if answer != "idle" && answer != "UPDATE_DOWNLOAD_INTERRUPTED" || c.ends(t, intentFile) != "" {
			t.Error(answer)
		}
		if _, err := os.Lstat(c.stage()); !errors.Is(err, fs.ErrNotExist) {
			t.Error("the folder stays", err)
		}
	}},
	{"retire an empty download beside an offer", func(t *testing.T, c *cutOff) {
		c.empty(t)
		c.put(t, readyFile, c.previous)
	}, retireEmpty, func(t *testing.T, c *cutOff, answer string) {
		if c.ends(t, readyFile) != c.previous {
			t.Error("the offer changed")
		}
		if answer != "ready" || c.ends(t, intentFile) != "" {
			t.Error(answer, c.ends(t, intentFile))
		}
		if _, err := os.Lstat(c.stage()); !errors.Is(err, fs.ErrNotExist) {
			t.Error("the folder stays", err)
		}
	}},
	{"settle a published download", func(t *testing.T, c *cutOff) {
		c.put(t, readyFile, c.offer)
	}, func(t *testing.T, c *cutOff, r *Repo) error {
		return r.finishLocal(t.Context(), c.root, c.open(t, c.stage()), filepath.Base(c.stage()), digestOf([]byte(c.pending)), os.Getppid(), digestOf([]byte(c.offer)))
	}, func(t *testing.T, c *cutOff, answer string) {
		if answer != "ready" || c.ends(t, intentFile) != "" || c.ends(t, readyFile) != c.offer || len(c.removed) != 0 || content(t, filepath.Join(c.stage(), "github-updates"), zip) != archived {
			t.Error(answer, c.removed)
		}
	}},
}

func retireEmpty(t *testing.T, c *cutOff, r *Repo) error {
	return r.retireLocal(t.Context(), c.root, c.open(t, c.stage()), filepath.Base(c.stage()), digestOf([]byte(c.pending)), os.Getppid())
}

func (c *cutOff) left(t *testing.T) []string {
	t.Helper()
	found, err := leftovers(c.open(t, c.root))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// A command dies before any of its changes, then the start after it before any of
// its own, and the start after that one ends it all.
func TestAStepOnARecordThatIsCutOffIsEndedByAStart(t *testing.T) {
	table := readSettleTable(t)
	origins := map[string]int{}
	for _, step := range cutSteps {
		t.Run(step.name, func(t *testing.T) {
			for first, whole := 0, false; !whole; first++ {
				for second := 0; ; second++ {
					c := newCutOff(t, table)
					step.prepare(t, c)
					taken := 0
					err := step.run(t, c, killing(c.disk(), first, &taken))
					if whole = taken <= first; whole != (err == nil) {
						t.Fatalf("cut at %d of %d: %v", first, taken, err)
					}
					for _, name := range c.left(t) {
						if origin, ok := retiredFrom(name); ok {
							name = "retired " + origin
						}
						origins[name]++
					}
					taken = 0
					c.start(t, killing(c.disk(), second, &taken))
					for _, name := range c.left(t) {
						origins["a start: "+strings.TrimSuffix(name, name[max(0, len(name)-32):])]++
					}
					answer, _ := c.start(t, c.disk())
					if left := c.left(t); len(left) != 0 {
						t.Error("left", left)
					}
					c.once(t)
					step.ended(t, c, answer)
					if t.Failed() {
						t.Fatalf("the step was cut at %d, the start at %d", first, second)
					}
					if taken <= second {
						break
					}
				}
			}
		})
	}
	for _, name := range []string{exchangeFile, retiringInterrupted, "retired " + intentFile, "retired " + exchangeFile, "retired " + retiringInterrupted} {
		if origins[name] == 0 {
			t.Errorf("no step was cut at %s: %v", name, origins)
		}
	}
	for _, word := range []string{"download-pending", "ready-exchange"} {
		if origins["a start: "+retirementPrefix+word+"-"] == 0 {
			t.Errorf("no start was cut while it retired %s: %v", word, origins)
		}
	}
}

// Of the table, the rows whose start retires a record: cut there, and in the
// recovery from it.
func TestARecoveryOfTheTableThatIsCutOffIsEndedByTheNext(t *testing.T) {
	table := readSettleTable(t)
	var reached []string
	for _, row := range table.rows {
		if len(row.After) == 0 || row.Discard != "" {
			continue
		}
		t.Run(row.Name, func(t *testing.T) {
			for first := 0; ; first++ {
				for second := 0; ; second++ {
					folder := witnessedTableFolder(t, table, row)
					want := folder.left(t, row, folder.seen(t))
					c := &cutOff{settleMachine: newSettleMachine(row, folder), root: folder.root, removed: map[string]int{}}
					taken := 0
					c.start(t, killing(c.disk(), first, &taken))
					if taken <= first {
						return
					}
					if len(c.left(t)) == 0 {
						break
					}
					if !slices.Contains(reached, row.Name) {
						reached = append(reached, row.Name)
					}
					taken = 0
					c.start(t, killing(c.disk(), second, &taken))
					answer, blockedBy := c.start(t, c.disk())
					allowed := []string{row.Answer}
					// What ended is told once: by the start that ends it, or by none.
					if row.Answer == "UPDATE_DOWNLOAD_INTERRUPTED" || row.Answer == "UPDATE_ROLLED_BACK" {
						allowed = append(allowed, "idle")
					}
					if !slices.Contains(allowed, answer) || blockedBy != row.blockedBy {
						t.Errorf("%s (%s), want one of %v (%s)", answer, blockedBy, allowed, row.blockedBy)
					}
					sameFolder(t, folder.seen(t), want)
					c.once(t)
					if t.Failed() {
						t.Fatalf("cut at %d, and then at %d", first, second)
					}
					if taken <= second {
						break
					}
				}
			}
		})
	}
	var retiring []string
	for _, row := range table.rows {
		retires := slices.ContainsFunc([]string{intentFile, readyFile, restoreFile}, func(name string) bool {
			gone, named := row.After[name]
			return named && gone == nil
		})
		if retires && row.Discard == "" {
			retiring = append(retiring, row.Name)
		}
	}
	if len(retiring) == 0 || !slices.Equal(reached, retiring) {
		t.Errorf("cut in the retirement of %q, want %q", reached, retiring)
	}
}

// evidence is every entry with its kind, mode, links and content.
func evidence(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var is unix.Stat_t
		if err := unix.Lstat(path, &is); err != nil {
			return err
		}
		text := ""
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text = string(data)
		} else if entry.Type() == fs.ModeSymlink {
			if text, err = os.Readlink(path); err != nil {
				return err
			}
		}
		found[path] = fmt.Sprint(is.Ino, is.Mode, is.Nlink, text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func retiredName(origin string) string {
	for word, name := range retirementOrigins {
		if name == origin {
			return retirementPrefix + word + "-" + retiredID
		}
	}
	panic(origin)
}

// leave has one state that a start puts back, by the origin of its leftover.
func (c *cutOff) leave(t *testing.T, origin, name string) string {
	t.Helper()
	data := c.pending
	switch origin {
	case exchangeFile:
		data = c.previous
		c.put(t, readyFile, c.offer)
	case readyFile:
		data = c.offer
	case restoreFile:
		data = string(c.folder.text(t, "restore, helper named", ""))
	}
	if origin == exchangeFile {
		// Only an exchange has the record of the download beside it.
	} else if err := os.Remove(filepath.Join(c.root, intentFile)); err != nil {
		t.Fatal(err)
	}
	c.put(t, name, data)
	return filepath.Join(c.root, name)
}

func do(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func TestWhatIsNotTheWorkOfOneCutOffStepStaysFenced(t *testing.T) {
	table := readSettleTable(t)
	fence := func(name string, arrange func(*testing.T, *cutOff)) {
		t.Run(name, func(t *testing.T) {
			c := newCutOff(t, table)
			arrange(t, c)
			before := evidence(t, c.root)
			for range 2 {
				if answer, _ := c.start(t, New()); answer != "UPDATE_RECOVERY_UNAVAILABLE" {
					t.Error(answer)
				}
			}
			sameFolder(t, evidence(t, c.root), before)
		})
	}
	for _, origin := range retirementOrigins {
		private := retiredName(origin)
		names := []string{private}
		own := origin == exchangeFile || origin == retiringInterrupted // a name that only a step has
		if own {
			names = append(names, origin)
		}
		for _, name := range names {
			fence(name+" is a link", func(t *testing.T, c *cutOff) {
				at := c.leave(t, origin, name)
				aside := filepath.Join(filepath.Dir(c.root), "aside")
				do(t, os.Rename(at, aside), os.Symlink(aside, at))
			})
			fence(name+" has two names", func(t *testing.T, c *cutOff) {
				do(t, os.Link(c.leave(t, origin, name), filepath.Join(filepath.Dir(c.root), "aside")))
			})
			fence(name+" is open to others", func(t *testing.T, c *cutOff) {
				do(t, os.Chmod(c.leave(t, origin, name), 0o640))
			})
			fence(name+" is a folder", func(t *testing.T, c *cutOff) {
				at := c.leave(t, origin, name)
				do(t, os.Remove(at), os.Mkdir(at, 0o700))
			})
			if origin != intentFile {
				fence(name+" is no record", func(t *testing.T, c *cutOff) {
					c.leave(t, origin, name)
					c.put(t, name, "foreign")
				})
			}
			if origin == intentFile || origin == retiringInterrupted {
				fence(name+" and a new intent", func(t *testing.T, c *cutOff) {
					c.leave(t, origin, name)
					c.put(t, intentFile, "foreign")
				})
			}
		}
		if origin != intentFile {
			fence(private+" and its origin", func(t *testing.T, c *cutOff) {
				c.leave(t, origin, private)
				c.put(t, origin, "foreign")
			})
		}
		fence(private+" twice", func(t *testing.T, c *cutOff) {
			c.leave(t, origin, private)
			c.put(t, strings.Replace(private, "0123", "4567", 1), content(t, c.root, private))
		})
		for _, unknown := range []string{
			retirementPrefix + retiredID, retirementPrefix, private + "0", private[:len(private)-1], strings.Replace(private, "abcdef", "ABCDEF", 1),
			retirementPrefix + "refused-" + retiredID, retirementPrefix + "-" + retiredID, retirementPrefix + "download-pending.json-" + retiredID, private + "\n",
		} {
			fence(fmt.Sprintf("%s as %q", origin, unknown), func(t *testing.T, c *cutOff) { c.leave(t, origin, unknown) })
		}
	}
	fence("two origins", func(t *testing.T, c *cutOff) {
		c.leave(t, retiringInterrupted, retiredName(retiringInterrupted))
		c.put(t, retiredName(intentFile), c.pending)
	})
	// Of the exchange only its two states are known.
	for name, is := range map[string]func(c *cutOff) (pending, ready, displaced string){
		"both new":         func(c *cutOff) (string, string, string) { return c.pending, c.offer, c.offer },
		"both old":         func(c *cutOff) (string, string, string) { return c.pending, c.previous, c.previous },
		"no offer":         func(c *cutOff) (string, string, string) { return c.pending, "", c.offer },
		"a foreign offer":  func(c *cutOff) (string, string, string) { return c.pending, "foreign", c.offer },
		"no intent":        func(c *cutOff) (string, string, string) { return "", c.offer, c.previous },
		"a foreign intent": func(c *cutOff) (string, string, string) { return "foreign", c.offer, c.previous },
		"an intent of a third": func(c *cutOff) (string, string, string) {
			return strings.ReplaceAll(c.pending, downloadID, operationID), c.offer, c.previous
		},
		"an unfinished intent": func(c *cutOff) (string, string, string) {
			return strings.Replace(c.pending, "verifying", "downloading", 1), c.offer, c.previous
		},
		"another archive": func(c *cutOff) (string, string, string) {
			return c.pending, strings.Replace(c.offer, digestOf([]byte(archived)), digest, 1), c.previous
		},
		"an old offer in use": func(c *cutOff) (string, string, string) {
			return c.pending, c.offer, strings.Replace(c.previous, `"operation":null`, `"operation":null,"archiveReleased":true`, 1)
		},
	} {
		for _, at := range []string{exchangeFile, retiredName(exchangeFile)} {
			fence(name+" at "+at, func(t *testing.T, c *cutOff) {
				pending, ready, displaced := is(c)
				do(t, os.Remove(filepath.Join(c.root, intentFile)))
				for file, data := range map[string]string{intentFile: pending, readyFile: ready, at: displaced} {
					if data != "" {
						c.put(t, file, data)
					}
				}
			})
		}
	}
}

// Only a start puts anything back, and only for its own folder while it is wanted.
func TestNoLiveCommandRecovers(t *testing.T) {
	table := readSettleTable(t)
	for _, origin := range retirementOrigins {
		for _, name := range slices.Compact([]string{retiredName(origin), origin}) {
			if name == intentFile || name == readyFile || name == restoreFile {
				continue
			}
			t.Run(name, func(t *testing.T) {
				c := newCutOff(t, table)
				c.leave(t, origin, name)
				before := evidence(t, c.root)
				if owner, err := New().Claim(c.root); err == nil {
					owner.Release()
					t.Error("a live claim was given")
				}
				s := c.service(New())
				if _, err := s.Reconcile(t.Context(), service.ReconcileCommand{Root: c.root}); err == nil {
					t.Error("a live command ran")
				}
				if _, err := s.Unprepare(t.Context(), service.UnprepareCommand{Root: c.root, Slot: settleSlot}); err == nil {
					t.Error("a live command ran")
				}
				ended, end := context.WithCancel(t.Context())
				end()
				elsewhere := placeOf(c.root)
				elsewhere.Inode++
				if _, err := New().Recover(ended, c.root, nil); err == nil {
					t.Error("a cancelled start recovered")
				}
				if _, err := New().Recover(t.Context(), c.root, &elsewhere); err == nil {
					t.Error("a start recovered another folder")
				}
				other, err := New().lock(c.root)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := New().Recover(t.Context(), c.root, nil); err == nil {
					t.Error("a start recovered under a live owner")
				}
				other.Release()
				sameFolder(t, evidence(t, c.root), before)
				here := placeOf(c.root)
				owner, err := New().Recover(t.Context(), c.root, &here)
				if err != nil {
					t.Fatal(err)
				}
				owner.Release()
				if left := c.left(t); len(left) != 0 {
					t.Error("left", left)
				}
			})
		}
	}
}

// What takes a name while a start puts a record back keeps its content.
func TestAStartNeverReplacesWhatArrivesDuringRecovery(t *testing.T) {
	table := readSettleTable(t)
	for _, name := range []string{retiredName(intentFile), retiringInterrupted} {
		for _, when := range []string{"at the origin", "at the leftover"} {
			t.Run(name+"/"+when, func(t *testing.T) {
				c := newCutOff(t, table)
				origin := intentFile
				if name == retiringInterrupted {
					origin = name
				}
				at := c.leave(t, origin, name)
				r := New()
				move, moved := r.system.exclusive, false
				r.system.exclusive = func(fd int, from, to string) error {
					if !moved {
						moved = true
						if when == "at the origin" {
							c.put(t, intentFile, "foreign")
						} else {
							do(t, os.Rename(at, filepath.Join(filepath.Dir(c.root), "aside")))
							c.put(t, name, "foreign")
						}
					}
					return move(fd, from, to)
				}
				if answer, _ := c.start(t, r); answer != "UPDATE_RECOVERY_UNAVAILABLE" || !moved {
					t.Error(answer)
				}
				if when == "at the origin" {
					if content(t, c.root, intentFile) != "foreign" || content(t, c.root, name) != c.pending {
						t.Error("a record was replaced")
					}
				} else if content(t, c.root, name) != "foreign" || c.ends(t, intentFile) != "" {
					t.Error("a foreign record became the intent")
				}
			})
		}
	}
}

// besideOffer is an earlier offer, and nothing yet of the download that replaces it.
func besideOffer(t *testing.T, table settleTable) *cutOff {
	t.Helper()
	c := newCutOff(t, table)
	do(t, os.RemoveAll(c.stage()), os.Remove(filepath.Join(c.root, intentFile)))
	c.put(t, readyFile, c.previous)
	return c
}

// transferring is the record of the new download before it is verified.
func (c *cutOff) transferring() string {
	return strings.Replace(c.pending, `"verifying"`, `"downloading"`, 1)
}

// begun is the first record of the new download, which names no folder yet.
func (c *cutOff) begun(t *testing.T) string {
	t.Helper()
	before, _, found := strings.Cut(c.transferring(), `,"identity":`)
	if !found {
		t.Fatal("no identity")
	}
	return before + "}}\n"
}

// replace takes the steps of the supervised controller up to its new offer, and
// ends before the given one. The names are those of the phases it then leaves.
func (c *cutOff) replace(t *testing.T, r *Repo, steps int) (string, error) {
	t.Helper()
	private := "." + retiredID[:24]
	archives := filepath.Join(c.stage(), "github-updates")
	is := ""
	for i, step := range []struct {
		phase string
		take  func() error
	}{
		{"allocated", func() error {
			begun := c.begun(t)
			c.put(t, intentFile+private, begun)
			return r.publishLocal(t.Context(), c.root, c.open(t, c.root), intentFile+private, digestOf([]byte(begun)), "-", "-")
		}},
		{"a folder without a name", func() error { return os.Mkdir(c.stage(), 0o700) }},
		{"transferring", func() error {
			c.identify(t)
			c.put(t, intentFile+private, c.transferring())
			return os.Rename(filepath.Join(c.root, intentFile+private), filepath.Join(c.root, intentFile))
		}},
		{"part of an archive", func() error {
			return errors.Join(os.Mkdir(archives, 0o700), os.WriteFile(filepath.Join(archives, zip), []byte(archived[:50]), 0o600))
		}},
		{"verifying", func() error {
			do(t, os.WriteFile(filepath.Join(archives, zip), []byte(archived), 0o600))
			c.put(t, intentFile+private, c.pending)
			return os.Rename(filepath.Join(c.root, intentFile+private), filepath.Join(c.root, intentFile))
		}},
		{"offered", func() error {
			c.put(t, readyFile+private, c.offer)
			return r.publishLocal(t.Context(), c.root, c.open(t, c.root), readyFile+private, digestOf([]byte(c.offer)), digestOf([]byte(c.pending)), digestOf([]byte(c.previous)))
		}},
	} {
		if i == steps {
			break
		}
		is = step.phase
		if err := step.take(); err != nil {
			return is, err
		}
	}
	return is, nil
}

// identify writes the folder that is there now into the record of the download.
func (c *cutOff) identify(t *testing.T) {
	t.Helper()
	found, err := New().Look(c.root, delivery.FolderPrefix+downloadID)
	if err != nil || found == nil {
		t.Fatal(found, err)
	}
	c.folder.words["<dev>"], c.folder.words["<ino>"], c.folder.words["<birthtimeNs>"] = found.Identity.Device, found.Identity.Inode, found.Identity.Birth
	c.pending = string(c.folder.text(t, "download, verifying", ""))
}

// older is all there is of the earlier download.
func (c *cutOff) older(t *testing.T) map[string]string {
	t.Helper()
	return evidence(t, filepath.Join(c.root, delivery.FolderPrefix+earlierID))
}

// phases are what each step of a replacement leaves; behind the last one the new
// offer is there.
var phases = []string{"allocated", "a folder without a name", "transferring", "part of an archive", "verifying", "offered"}

// The supervised controller dies in any phase of a replacement, and the start
// after it at any change of its own. The next start offers the earlier update.
func TestAReplacementThatIsCutOffLeavesTheOlderOffer(t *testing.T) {
	table := readSettleTable(t)
	for steps := 1; steps < len(phases); steps++ {
		t.Run(phases[steps-1], func(t *testing.T) {
			cuts := 0
			for changes := 0; ; changes++ {
				c := besideOffer(t, table)
				older := c.older(t)
				phase, err := c.replace(t, New(), steps)
				if err != nil {
					t.Fatal(phase, err)
				}
				taken := 0
				c.start(t, killing(c.disk(), changes, &taken))
				if taken > changes {
					cuts++
				}
				for range 2 {
					if answer, blockedBy := c.start(t, c.disk()); answer != "ready" || blockedBy != "" {
						t.Errorf("%s (%s)", answer, blockedBy)
					}
				}
				if c.ends(t, readyFile) != c.previous || c.ends(t, intentFile) != "" || c.ends(t, interruptedFile) == "" {
					t.Error("the records", c.ends(t, readyFile), c.ends(t, intentFile), c.ends(t, interruptedFile))
				}
				for _, name := range []string{c.stage(), c.stage() + delivery.RemovingSuffix} {
					if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
						t.Error("the unfinished download stays", err)
					}
				}
				sameFolder(t, c.older(t), older)
				c.once(t)
				if t.Failed() {
					t.Fatalf("%s, the start cut at %d", phase, changes)
				}
				if taken <= changes {
					break
				}
			}
			if cuts < 3 {
				t.Errorf("only %d cuts", cuts)
			}
		})
	}
}

// Uninterrupted, the same steps make the new offer.
func TestAWholeReplacementIsTheNewOffer(t *testing.T) {
	c := besideOffer(t, readSettleTable(t))
	if phase, err := c.replace(t, New(), len(phases)); err != nil {
		t.Fatal(phase, err)
	}
	if answer, _ := c.start(t, c.disk()); answer != "ready" || c.ends(t, readyFile) != c.offer || c.ends(t, intentFile) != "" || len(c.removed) != 0 {
		t.Error(answer, c.ends(t, readyFile), c.removed)
	}
}

// Nothing of either download goes unless the whole of it is proven.
func TestAnUnfinishedReplacementThatIsNotProvenStays(t *testing.T) {
	table := readSettleTable(t)
	offer := func(from, to string) func(*testing.T, *cutOff) {
		return func(t *testing.T, c *cutOff) {
			t.Helper()
			changed := strings.Replace(c.previous, from, string(c.folder.fill(t, []byte(to))), 1)
			if changed == c.previous {
				t.Fatal("no", from)
			}
			c.put(t, readyFile, strings.ReplaceAll(changed, "\n", "")+"\n")
		}
	}
	bound := func(t *testing.T, c *cutOff) {
		t.Helper()
		source, _ := settleBuild("source")
		target, _ := settleBuild("target")
		binding, ok := slot.Bytes(release.Operation{ID: operationID, Source: source, Target: target}, false)
		if !ok {
			t.Fatal("no binding")
		}
		do(t, os.Mkdir(filepath.Join(c.root, operationID), 0o700))
		c.put(t, operationID+"/"+settled.Binding, string(binding))
		// The offer is the target of that operation.
		c.previous = strings.ReplaceAll(c.offer, downloadID, earlierID)
		c.put(t, readyFile, c.previous)
	}
	const none = `"operation":null`
	for name, row := range map[string]struct {
		change func(*testing.T, *cutOff)
		answer delivery.Code
	}{
		"an offer with an operation": {func(t *testing.T, c *cutOff) {
			bound(t, c)
			offer(none, `"operation":"<operation>"`)(t, c)
		}, delivery.StagingUnknown},
		"an offer with a preparation": {func(t *testing.T, c *cutOff) {
			bound(t, c)
			offer(none, none+`,"preparation":"<operation>"`)(t, c)
		}, delivery.StagingUnknown},
		"an offer with a helper":                               {offer(none, none+`,"helper":"<helper>"`), delivery.StagingUnknown},
		"an offer whose archive was given up":                  {offer(none, none+`,"archiveReleased":true`), delivery.StagingUnknown},
		"an offer that names no download":                      {offer(`,"downloadId":"`+earlierID+`"`, ``), delivery.StagingUnknown},
		"an offer whose archive is in the unfinished download": {offer(earlierID+"/github-updates", downloadID+"/github-updates"), delivery.StagingUnknown},
		"another build under the same download": {func(t *testing.T, c *cutOff) {
			c.put(t, intentFile, strings.Replace(c.pending, `"buildId":"a`, `"buildId":"b`, 1))
			c.put(t, readyFile, c.offer)
		}, delivery.StagingUnknown},
		"an offer whose folder is gone": {func(t *testing.T, c *cutOff) {
			do(t, os.Rename(filepath.Join(c.root, delivery.FolderPrefix+earlierID), filepath.Join(c.root, "aside")))
		}, settled.Unavailable},
		"a way back": {func(t *testing.T, c *cutOff) {
			bound(t, c)
			c.put(t, restoreFile, string(c.folder.text(t, "restore, helper named", "")))
		}, delivery.StagingUnknown},
		"a producer at work": {func(_ *testing.T, c *cutOff) { c.row.Producer = "alive" }, delivery.StagingUnknown},
		"an old record of a download": {func(t *testing.T, c *cutOff) {
			c.put(t, intentFile, string(c.folder.text(t, "download of an older version, no producer", "")))
		}, delivery.StagingUnknown},
		"a cleanup that did not finish": {func(_ *testing.T, c *cutOff) { c.row.Cleanup = "cut short" }, delivery.ExtractionUnconfirmed},
		"a folder without a name that holds something": {func(t *testing.T, c *cutOff) {
			c.put(t, intentFile, c.begun(t))
		}, delivery.StagingUnknown},
		"another folder": {func(t *testing.T, c *cutOff) {
			do(t, os.Rename(c.stage(), filepath.Join(c.root, "aside")), os.Mkdir(c.stage(), 0o700))
		}, delivery.FolderChanged},
		"the folder of the offer under the name of the download": {func(t *testing.T, c *cutOff) {
			at := filepath.Join(c.root, delivery.FolderPrefix+earlierID)
			do(t, os.Rename(c.stage(), filepath.Join(c.root, "aside")), os.Rename(at, c.stage()), os.Mkdir(at, 0o700))
		}, delivery.FolderChanged},
		"another folder where it was being removed": {func(t *testing.T, c *cutOff) {
			do(t, os.Mkdir(c.stage()+delivery.RemovingSuffix, 0o700))
		}, delivery.FolderDisplaced},
		"a folder that others enter": {func(t *testing.T, c *cutOff) { do(t, os.Chmod(c.stage(), 0o755)) }, delivery.StagingUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCutOff(t, table)
			c.put(t, readyFile, c.previous)
			row.change(t, c)
			before := evidence(t, c.root)
			for range 2 {
				if answer, _ := c.start(t, New()); answer != string(row.answer) {
					t.Errorf("%s, want %s", answer, row.answer)
				}
			}
			sameFolder(t, evidence(t, c.root), before)
		})
	}
}

// The offer changes while the unfinished download is removed: the record of the
// download stays, for a start that judges the two again.
func TestAnOfferThatChangesKeepsTheRecordOfTheDownload(t *testing.T) {
	c := newCutOff(t, readSettleTable(t))
	c.put(t, readyFile, c.previous)
	r := New()
	remove, other := r.system.clear, strings.Replace(c.previous, `"operation":null`, `"operation":null,"notes":"another"`, 1)
	r.system.clear = func(held *os.Root, name string) error {
		c.put(t, readyFile, other)
		return remove(held, name)
	}
	if answer, _ := c.start(t, r); answer != unsettled || c.ends(t, intentFile) != c.pending || c.ends(t, readyFile) != other {
		t.Error(answer, c.ends(t, intentFile), c.ends(t, readyFile))
	}
}

// The verifier may have left its marker as well, which names the new archive.
func TestAnUnfinishedReplacementEndsBehindTheMarker(t *testing.T) {
	c := newCutOff(t, readSettleTable(t))
	c.put(t, readyFile, c.previous)
	c.put(t, fenceFile, string(c.folder.text(t, "cleanup of an archive", "")))
	older := c.older(t)
	if answer, _ := c.start(t, New()); answer != "ready" || c.ends(t, readyFile) != c.previous || c.ends(t, intentFile) != "" || c.ends(t, fenceFile) != "" {
		t.Error(answer, c.ends(t, intentFile), c.ends(t, fenceFile))
	}
	sameFolder(t, c.older(t), older)
}

// Only a start ends a download beside an offer.
func TestNoLiveCommandEndsADownloadBesideAnOffer(t *testing.T) {
	c := newCutOff(t, readSettleTable(t))
	c.put(t, readyFile, c.previous)
	before := evidence(t, c.root)
	s := c.service(New())
	if _, err := s.Cleanup(t.Context(), service.CleanupCommand{Root: c.root}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reconcile(t.Context(), service.ReconcileCommand{Root: c.root}); err == nil {
		t.Error("a live command ended it")
	}
	sameFolder(t, evidence(t, c.root), before)
}
