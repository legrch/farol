//go:build darwin || linux

package delivery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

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
