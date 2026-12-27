//go:build darwin || linux

package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	transfer "github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

const fixtures = "../../../../../../../tests/fixtures/"

const (
	settleSlot  = "/Users/somebody/Applications/Farol.app"
	operationID = "77777777777777777777777777777777"
	earlierID   = "55555555555555555555555555555555"
	downloadID  = "66666666666666666666666666666666"
	helperPID   = 4343
	producerPID = 4242
)

// startedNow is the time of every start.
var startedNow = time.Date(2026, time.December, 24, 10, 11, 12, 13e6, time.UTC)

// settleRow is one folder of updates, and what a start says of it and leaves of it.
type settleRow struct {
	Name     string
	Files    map[string]json.RawMessage
	After    map[string]*string
	Answer   string
	Runs     string
	Slot     string
	Helper   string
	Producer string
	Accepted *bool
	Cleanup  string
	Verify   string
	Discard  string
	Reclaim  string
	Written  string
	Each     []string
	Core     *struct {
		Answer, BlockedBy string
		After             map[string]*string
	}
	phase, blockedBy string
}

type settleTable struct {
	parts, records map[string]json.RawMessage
	rows           []settleRow
}

func readSettleTable(t *testing.T) settleTable {
	t.Helper()
	table := settleTable{parts: map[string]json.RawMessage{}, records: map[string]json.RawMessage{}}
	for _, name := range []string{"update-released-records.json", "update-settle-table.json"} {
		var file struct {
			Parts, Records map[string]json.RawMessage
			Rows           []settleRow
		}
		data, err := os.ReadFile(fixtures + name)
		if err == nil {
			err = json.Unmarshal(data, &file)
		}
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(table.parts, file.Parts)
		maps.Copy(table.records, file.Records)
		for _, row := range file.Rows {
			if row.Core != nil {
				row.Answer, row.After, row.blockedBy = row.Core.Answer, row.Core.After, row.Core.BlockedBy
			}
			if row.Each == nil {
				row.Each = []string{""}
			}
			for _, phase := range row.Each {
				one := row
				one.phase, one.Name = phase, strings.ReplaceAll(row.Name, "<phase>", phase)
				table.rows = append(table.rows, one)
			}
		}
	}
	if len(table.rows) < 100 {
		t.Fatalf("only %d rows were read", len(table.rows))
	}
	return table
}

func settleBuild(side string) (release.Build, selection.Running) {
	is := map[string]struct{ version, number, id, digest, source string }{
		"source": {"0.5.34", "89", "1", "f", "1"},
		"target": {"0.5.35", "90", "a", "d", "a"},
		"other":  {"0.5.36", "91", "b", "c", "b"},
	}[side]
	id := strings.Repeat(is.id, 64)
	return release.Build{Digest: strings.Repeat(is.digest, 64), Version: is.version, BuildID: id}, selection.Running{
		Version: is.version, BuildVersion: is.number, BuildID: id, SourceCommit: strings.Repeat(is.source, 40),
		SourceTreeDigest: strings.Repeat(is.source, 64), Channel: "stable",
	}
}

// settleFolder is the folder of the updates of one row.
type settleFolder struct {
	settleTable
	root  string
	words map[string]string
}

func (f settleFolder) path(name string) string {
	for from, to := range map[string]string{"operation": operationID, "earlier": earlierID, "download/": "download-" + downloadID + "/"} {
		if rest, ok := strings.CutPrefix(name, from); ok && (rest == "" || strings.HasSuffix(from, "/") || rest[0] == '/' || rest[0] == '-') {
			return filepath.Join(f.root, to+rest)
		}
	}
	return filepath.Join(f.root, name)
}

var settleBlank = regexp.MustCompile(`"<[A-Za-z ]+>"`)

func (f settleFolder) fill(t *testing.T, raw []byte) []byte {
	return settleBlank.ReplaceAllFunc(raw, func(found []byte) []byte {
		key := string(found[1 : len(found)-1])
		if part, ok := f.parts[key]; ok {
			return f.fill(t, part)
		}
		word, ok := f.words[key]
		if !ok {
			t.Fatalf("the fixture has a blank nobody fills: %s", key)
		}
		return []byte(`"` + word + `"`)
	})
}

// text is a record as the desktop writes it.
func (f settleFolder) text(t *testing.T, name, phase string) []byte {
	t.Helper()
	raw, ok := f.records[name]
	if !ok && phase != "" {
		raw, ok = f.records[strings.ReplaceAll(name, phase, "<phase>")]
	}
	if !ok {
		t.Fatalf("no record %q", name)
	}
	f.words["<phase>"] = phase
	var line bytes.Buffer
	if err := json.Compact(&line, f.fill(t, raw)); err != nil {
		t.Fatal(err)
	}
	line.WriteByte('\n')
	return line.Bytes()
}

// seen is every file with its text and every folder. Temporary names have the
// random part that a kill leaves behind.
func (f settleFolder) seen(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == f.root || settleTemporary.MatchString(entry.Name()) {
			return err
		}
		if entry.IsDir() {
			found[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		found[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

var settleTemporary = regexp.MustCompile(`(?:\.|receipt-)[a-f0-9]{24}$`)

func newSettleFolder(t *testing.T, table settleTable, row settleRow) settleFolder {
	t.Helper()
	f := settleFolder{settleTable: table, root: updateRoot(t)}
	source, _ := settleBuild("source")
	target, runs := settleBuild("target")
	stageOf := f.path("download/")
	if err := os.Mkdir(stageOf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageOf, "part"), []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := New().Look(f.root, "download-"+downloadID)
	if err != nil || found == nil {
		t.Fatal(found, err)
	}
	f.words = map[string]string{
		"<product>": "Farol", "<bundleId>": "io.github.legrch.farol", "<archiveName>": "Farol-0.5.35-darwin-arm64.zip",
		"<targetCommit>": runs.SourceCommit, "<targetTree>": runs.SourceTreeDigest, "<targetBuildId>": target.BuildID, "<targetDigest>": target.Digest,
		"<sourceBuildId>": source.BuildID, "<sourceDigest>": source.Digest, "<archiveDigest>": strings.Repeat("e", 64),
		"<earlierId>": earlierID, "<earlierBuildId>": strings.Repeat("4", 64), "<earlierDigest>": strings.Repeat("3", 64),
		"<operationId>": operationID, "<operationRoot>": filepath.Join(f.root, operationID), "<downloadId>": downloadID,
		"<handle>": filepath.Join(stageOf, "github-updates/3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip"),
		"<dev>":    found.Identity.Device, "<ino>": found.Identity.Inode, "<birthtimeNs>": found.Identity.Birth,
		"<now>": startedNow.Format(instantForm), "<climbing>": f.root + "/../elsewhere/archive.zip",
	}
	f.words["<ending with a NUL>"] = f.words["<handle>"] + `\u0000`
	f.words["<ending with a line>"] = f.words["<operationRoot>"] + `\n`
	for name, raw := range row.Files {
		at := f.path(name)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(at, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var record string
		var data []byte
		if json.Unmarshal(raw, &record) == nil {
			data = f.text(t, record, row.phase)
		} else {
			var is struct{ Raw string }
			if err := json.Unmarshal(raw, &is); err != nil {
				t.Fatal(err)
			}
			data = []byte(is.Raw)
		}
		if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o700), os.WriteFile(at, data, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// settleMachine is what a start asks of the Mac beside its files. Each package and
// each archive is only named, and never opened.
type settleMachine struct {
	swapped bool
	row     settleRow
	folder  settleFolder
	runs    string
	// producer is one more process that ended.
	producer int64
	client.PackageExtraction
}

func (m *settleMachine) Newer(context.Context, selection.Installed, selection.Channel) selection.Result {
	panic("a start searched for a release")
}

func (m *settleMachine) Bring(context.Context, string, string, transfer.Archive, func(int64)) (string, error) {
	panic("a start downloaded a package")
}

func (m *settleMachine) GiveUp(context.Context, string, string, transfer.Archive) error {
	if m.row.Reclaim != "" {
		return transfer.Refuse(selection.PackageMismatch, transfer.ReasonVerify)
	}
	return nil
}

func (m *settleMachine) Open(context.Context, string, string, selection.Manifest) (string, client.PackageExtraction, error) {
	switch m.row.Verify {
	case "":
		return "/verified/Farol.app", m, nil
	case "unknown":
		return "", nil, transfer.Uncertain(transfer.ReasonCleanup)
	case "known":
		return "", nil, transfer.Refuse(selection.PackageMismatch, transfer.ReasonVerify)
	}
	return "", nil, transfer.Refuse(selection.PackageMismatch, transfer.Reason(m.row.Verify))
}

func (m *settleMachine) Root() string { return filepath.Join(m.folder.root, "fixture-extraction") }
func (m *settleMachine) MatchesBundle(i delivery.Identity) bool {
	got, _, _, err := Metadata(unix.AT_FDCWD, filepath.Join(m.Root(), "Farol.app"))
	return err == nil && got == i && !m.swapped
}

// A fixture move only. The exclusive syscall and content check have native tests.
func (m *settleMachine) Place(ctx context.Context, root, id, digest string, fence func(context.Context) error) error {
	if err := fence(ctx); err != nil {
		return err
	}
	return os.Rename(filepath.Join(m.Root(), "Farol.app"), filepath.Join(root, id, settled.Copy))
}

func (m *settleMachine) SameBundle() bool { return !m.swapped }

func (m *settleMachine) Remove() error {
	if m.row.Discard != "" {
		return errors.New("it stays")
	}
	return nil
}

func placeOf(path string) lease.Place {
	is, _, _, _ := Metadata(unix.AT_FDCWD, path)
	device, _ := strconv.ParseUint(is.Device, 10, 64)
	inode, _ := strconv.ParseUint(is.Inode, 10, 64)
	return lease.Place{Path: path, Device: device, Inode: inode}
}

func (m *settleMachine) CleanUp(_ context.Context, root string) lease.Report {
	at := placeOf(root)
	report := lease.Report{Root: &at, Scanned: []lease.Place{at}}
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if entry.IsDir() {
			report.Scanned = append(report.Scanned, placeOf(filepath.Join(root, entry.Name())))
		}
	}
	switch m.row.Cleanup {
	case "kept":
		report.Kept = append(report.Kept, lease.Kept{Entry: "/elsewhere/one"})
	case "cut short":
		report.Skip(root)
	}
	return report
}

func (m *settleMachine) Self(context.Context) (delivery.Producer, error) {
	panic("a start began a download")
}

func (m *settleMachine) Ended(_ context.Context, pid, _ int64) bool {
	return (pid == producerPID || m.producer != 0 && pid == m.producer) && m.row.Producer == ""
}

func (m *settleMachine) Gone(_ context.Context, pid int64) bool {
	return pid == helperPID && m.row.Helper == ""
}

func (m *settleMachine) Booted() (int64, bool) {
	written := time.Now()
	switch m.row.Written {
	case "before the boot":
		return written.Add(11 * time.Minute).UnixMilli(), true
	case "near the boot":
		return written.Add(9 * time.Minute).UnixMilli(), true
	}
	return written.Add(-time.Hour).UnixMilli(), true
}

func (m *settleMachine) Select(delivery.Image) {}

func (m *settleMachine) Holds(_ context.Context, slot string, build release.Build) (bool, error) {
	held := m.row.Slot
	if held == "" {
		held = m.runs
	}
	if held == "nothing" || slot != settleSlot {
		return false, unix.ENOENT
	}
	is, _ := settleBuild(held)
	return is == build, nil
}

func (m *settleMachine) Milliseconds() (int64, bool) { return startedNow.UnixMilli(), true }

// start is one start of Farol over the folder: its answer as the window would name
// it, and why a ready update was not installed.
func (m *settleMachine) start(t *testing.T, disk *Repo) (answer, blockedBy string) {
	t.Helper()
	s := m.service(disk)
	_, running := settleBuild(m.runs)
	command := service.SettleCommand{Root: m.folder.root, Slot: settleSlot, Running: running}
	result, err := s.Settle(t.Context(), command)
	if err == nil && result.Outcome == service.Asked {
		command.Source = &service.Source{}
		if m.row.Accepted == nil {
			build, _ := settleBuild(m.runs)
			command.Source.Digest = build.Digest
		}
		result, err = s.Settle(t.Context(), command)
	}
	var failure *delivery.Failure
	switch {
	case errors.As(err, &failure):
		if !failure.Unknown {
			t.Errorf("%s does not fence", failure.Code)
		}
		return string(failure.Code), ""
	case err != nil:
		t.Fatal(err)
	case result.Outcome == service.Interrupted:
		return "UPDATE_DOWNLOAD_INTERRUPTED", ""
	case result.Outcome == service.Ended && result.Phase == "rolled_back":
		return "UPDATE_ROLLED_BACK", ""
	case result.Outcome == service.Offered:
		return "ready", string(result.BlockedBy)
	case result.Outcome == service.Ended, result.Outcome == service.Idle:
		return "idle", ""
	}
	t.Fatalf("%+v", result)
	return "", ""
}

func newSettleMachine(row settleRow, folder settleFolder) *settleMachine {
	runs := row.Runs
	if runs == "" {
		runs = "source"
	}
	return &settleMachine{row: row, folder: folder, runs: runs}
}

// left is what the row says that the start leaves.
func (f settleFolder) left(t *testing.T, row settleRow, before map[string]string) map[string]string {
	t.Helper()
	for name, record := range row.After {
		at := f.path(name)
		if strings.HasSuffix(name, "/") {
			maps.DeleteFunc(before, func(path, _ string) bool { return strings.HasPrefix(path, at+"/") })
		} else if record == nil {
			delete(before, at)
		} else {
			before[at] = string(f.text(t, *record, row.phase))
		}
	}
	return before
}

func sameFolder(t *testing.T, got, want map[string]string) {
	t.Helper()
	for path := range maps.Keys(want) {
		if text, ok := got[path]; !ok || text != want[path] {
			t.Errorf("%s:\n got %q (%v)\nwant %q", path, text, ok, want[path])
		}
	}
	for path, text := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s was left: %q", path, text)
		}
	}
}

// The shared rows describe the effect. Successful removal requires the
// actual on-disk identity, which a portable JSON fixture cannot supply.
func witnessedTableFolder(t *testing.T, table settleTable, row settleRow) settleFolder {
	t.Helper()
	f := newSettleFolder(t, table, row)
	const copyPath = "operation/staged.app/"
	_, exists := row.Files[copyPath]
	if _, removed := row.After[copyPath]; !removed || !exists {
		return f
	}
	disk := New()
	entry, err := disk.Look(filepath.Join(f.root, operationID), settled.Copy)
	if err != nil || entry == nil {
		t.Fatal(entry, err)
	}
	kept, record, err := disk.Ready(f.root)
	if err != nil || kept == nil {
		t.Fatal(kept, err)
	}
	kept.Staged = &entry.Identity
	if _, err := disk.Keep(f.root, *kept, record.Digest); err != nil {
		t.Fatal(err)
	}
	return f
}

// The desktop's TypeScript plays the same table for the route that has no engine.
func TestAStartOfTheTable(t *testing.T) {
	table := readSettleTable(t)
	for _, row := range table.rows {
		t.Run(row.Name, func(t *testing.T) {
			folder := witnessedTableFolder(t, table, row)
			want := folder.left(t, row, folder.seen(t))
			answer, blockedBy := newSettleMachine(row, folder).start(t, New())
			if answer != row.Answer || blockedBy != row.blockedBy {
				t.Errorf("answer = %s (%s), want %s (%s)", answer, blockedBy, row.Answer, row.blockedBy)
			}
			sameFolder(t, folder.seen(t), want)
			if blockedBy == "" {
				return
			}
			// The owner is asked at every later start as well, until he says so.
			for range 2 {
				if answer, blockedBy := newSettleMachine(row, folder).start(t, New()); answer != "ready" || blockedBy != row.blockedBy {
					t.Errorf("a later start: %s (%s)", answer, blockedBy)
				}
			}
			sameFolder(t, folder.seen(t), want)
		})
	}
}

// killed is a disk that takes so many changes and then no more, as if the process
// had ended there. The error of the last one says nothing about it.
func killed(changes int, taken *int) *Repo { return killing(New(), changes, taken) }

func killing(r *Repo, changes int, taken *int) *Repo {
	whole := r.system
	allowed := func() bool { *taken++; return *taken <= changes }
	r.system.create = func(at int, name string) (*os.File, error) {
		if !allowed() {
			return nil, unix.EIO
		}
		return whole.create(at, name)
	}
	r.system.rename = func(from int, name string, to int, other string) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.rename(from, name, to, other)
	}
	r.system.exclusive = func(at int, name, other string) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.exclusive(at, name, other)
	}
	r.system.exchange = func(at int, name, other string) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.exchange(at, name, other)
	}
	r.system.sync = func(file *os.File) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.sync(file)
	}
	r.system.unlink = func(at int, name string, flags int) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.unlink(at, name, flags)
	}
	r.system.clear = func(held *os.Root, name string) error {
		if !allowed() {
			return unix.EIO
		}
		return whole.clear(held, name)
	}
	return r
}

// A start that was cut off at any change is ended by the next one, which leaves
// what an undisturbed one leaves. It cannot tell the owner again what the first
// one did: a restart that ended is then over, and a ready update is only ready.
func TestAStartThatIsCutOffIsEndedByTheNext(t *testing.T) {
	table := readSettleTable(t)
	cuts := 0
	for _, row := range table.rows {
		if len(row.After) == 0 || row.Discard != "" {
			continue
		}
		t.Run(row.Name, func(t *testing.T) {
			for changes := 0; ; changes++ {
				folder := witnessedTableFolder(t, table, row)
				want := folder.left(t, row, folder.seen(t))
				taken := 0
				newSettleMachine(row, folder).start(t, killed(changes, &taken))
				if taken <= changes {
					return
				}
				cuts++
				answer, blockedBy := newSettleMachine(row, folder).start(t, New())
				allowed := []string{row.Answer}
				switch row.Answer {
				case "UPDATE_ROLLED_BACK", "UPDATE_DOWNLOAD_INTERRUPTED":
					allowed = append(allowed, "idle")
				}
				if !slices.Contains(allowed, answer) {
					t.Errorf("cut at change %d: %s, want one of %v", changes, answer, allowed)
				}
				if blockedBy != row.blockedBy {
					t.Errorf("cut at change %d: blocked by %q, want %q", changes, blockedBy, row.blockedBy)
				}
				sameFolder(t, folder.seen(t), want)
				if t.Failed() {
					t.Fatalf("cut at change %d", changes)
				}
			}
		})
	}
	if cuts < 100 {
		t.Errorf("only %d cuts were made", cuts)
	}
}

func TestTheMarkerStaysInAnotherRootAndOnceItChanged(t *testing.T) {
	r, root := New(), updateRoot(t)
	path := filepath.Join(root, fenceFile)
	if err := os.WriteFile(path, []byte(`{"schema":"farol.update-package-cleanup/1","handle":"/a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	marker, err := r.Marker(root)
	if err != nil || marker == nil || !marker.Formed {
		t.Fatal(marker, err)
	}
	is := placeOf(root)
	other := is
	other.Inode++
	changed := *marker
	changed.Raw = append(slices.Clone(marker.Raw), ' ')
	if r.DropMarker(root, *marker, other) == nil || r.DropMarker(root, changed, is) == nil {
		t.Error("it was removed")
	}
	if err := r.DropMarker(root, *marker, is); err != nil || names(t, root) != "" {
		t.Error(names(t, root), err)
	}
}

// Another folder takes the name right before the removal. It holds the same, and
// nobody has checked it.
func TestWhatTakesTheNameOfACheckedFolderKeepsItsContent(t *testing.T) {
	source, _ := settleBuild("source")
	target, _ := settleBuild("target")
	op := release.Operation{ID: operationID, Source: source, Target: target}
	binding, ok := slot.Bytes(op, false)
	if !ok {
		t.Fatal("no binding")
	}
	raw := []byte(`{"schema":"farol.update-package-cleanup/1","handle":"/a"}`)
	fill := func(root string) {
		at := filepath.Join(root, operationID)
		if err := errors.Join(os.MkdirAll(filepath.Join(at, settled.Copy, "Contents"), 0o700), os.WriteFile(filepath.Join(at, settled.Binding), binding, 0o600),
			os.WriteFile(filepath.Join(root, fenceFile), raw, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	there := func(path string) bool { _, err := os.Lstat(path); return err == nil }

	t.Run("the folder of an operation", func(t *testing.T) {
		r, root := New(), updateRoot(t)
		fill(root)
		at, aside := filepath.Join(root, operationID), filepath.Join(root, "aside")
		found, err := r.Look(at, settled.Copy)
		if err != nil || found == nil {
			t.Fatalf("copy witness: %+v %v", found, err)
		}
		clear := r.system.clear
		r.system.clear = func(held *os.Root, name string) error {
			if err := os.Rename(at, aside); err != nil {
				t.Fatal(err)
			}
			fill(root)
			return clear(held, name)
		}
		if err := r.DropCopy(root, op, false, settled.AtStartup, &found.Identity); !errors.Is(err, errChanged) {
			t.Errorf("it is said to be done: %v", err)
		}
		if !there(filepath.Join(at, settled.Copy, "Contents")) || names(t, filepath.Join(aside, settled.Copy)) != "" {
			t.Error("the wrong copy was removed")
		}
	})
	t.Run("the update root", func(t *testing.T) {
		r, root := New(), updateRoot(t)
		fill(root)
		marker, err := r.Marker(root)
		if err != nil {
			t.Fatal(err)
		}
		is, aside, unlink := placeOf(root), root+"-aside", r.system.unlink
		r.system.unlink = func(at int, name string, flags int) error {
			if err := errors.Join(os.Rename(root, aside), os.Mkdir(root, 0o700)); err != nil {
				t.Fatal(err)
			}
			fill(root)
			return unlink(at, name, flags)
		}
		if err := r.DropMarker(root, *marker, is); err != nil {
			t.Error(err)
		}
		if !there(filepath.Join(root, fenceFile)) || there(filepath.Join(aside, fenceFile)) {
			t.Error("the wrong marker was removed")
		}
	})
}

func TestACopyStaysInAFolderThatIsNotWhatARestartMade(t *testing.T) {
	source, _ := settleBuild("source")
	target, _ := settleBuild("target")
	op := release.Operation{ID: operationID, Source: source, Target: target}
	binding, _ := slot.Bytes(op, false)
	for name, change := range map[string]func(at string) error{
		"another place": func(at string) error {
			shared, _ := slot.Bytes(op, true)
			return os.WriteFile(filepath.Join(at, settled.Binding), shared, 0o600)
		},
		"no binding":        func(at string) error { return os.Remove(filepath.Join(at, settled.Binding)) },
		"something more":    func(at string) error { return os.WriteFile(filepath.Join(at, "journal.json"), nil, 0o600) },
		"others may enter":  func(at string) error { return os.Chmod(at, 0o755) },
		"a link to another": func(at string) error { return errors.Join(os.Rename(at, at+"-real"), os.Symlink(at+"-real", at)) },
	} {
		t.Run(name, func(t *testing.T) {
			r, root := New(), updateRoot(t)
			at := filepath.Join(root, operationID)
			if err := errors.Join(os.MkdirAll(filepath.Join(at, settled.Copy), 0o700), os.WriteFile(filepath.Join(at, settled.Binding), binding, 0o600), change(at)); err != nil {
				t.Fatal(err)
			}
			if r.DropCopy(root, op, false, settled.AtStartup, nil) == nil {
				t.Error("it is said to be done")
			}
			if _, err := os.Stat(filepath.Join(at, settled.Copy)); err != nil {
				t.Error("the copy is gone")
			}
		})
	}
}

func TestARefusalHoldsOnlyItsOwnPackage(t *testing.T) {
	source, _ := settleBuild("source")
	target, _ := settleBuild("target")
	other, _ := settleBuild("other")
	op := release.Operation{ID: operationID, Source: source, Target: target}
	for name, row := range map[string]struct {
		write func(r *Repo, root string) error
		want  bool
	}{
		"nothing":      {func(*Repo, string) error { return nil }, false},
		"this package": {func(r *Repo, root string) error { return r.KeepRefusal(root, op, settled.NotStarted) }, true},
		"another code": {func(r *Repo, root string) error { return r.KeepRefusal(root, op, "process_identity") }, false},
		"another package": {func(r *Repo, root string) error {
			return r.KeepRefusal(root, release.Operation{ID: op.ID, Source: source, Target: other}, settled.NotStarted)
		}, false},
		"one of two": {func(r *Repo, root string) error {
			return errors.Join(r.KeepRefusal(root, release.Operation{ID: earlierID, Source: source, Target: other}, settled.NotStarted), r.KeepRefusal(root, op, settled.NotStarted))
		}, true},
		"one that nobody can read": {func(_ *Repo, root string) error {
			return os.WriteFile(filepath.Join(root, operationID+"-refusal.json"), []byte("{"), 0o600)
		}, true},
		"another name": {func(_ *Repo, root string) error {
			return os.WriteFile(filepath.Join(root, "x-refusal.json"), []byte("{"), 0o600)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, root := New(), updateRoot(t)
			if err := row.write(r, root); err != nil {
				t.Fatal(err)
			}
			if got, err := r.Refused(root, target); err != nil || got != row.want {
				t.Error(got, err)
			}
		})
	}
	if _, err := New().Refused("/none/installed-updates", target); err == nil {
		t.Error("nobody looked, and nothing is said to be refused")
	}
}

func TestARecordThatIsALinkIsDamaged(t *testing.T) {
	r, root := New(), updateRoot(t)
	for _, name := range []string{readyFile, receiptFile, restoreFile, fenceFile} {
		if err := os.Symlink("/elsewhere", filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	_, _, ready := r.Ready(root)
	_, _, receipt := r.Receipt(root)
	_, restore := r.Restore(root)
	_, marker := r.Marker(root)
	for _, err := range []error{ready, receipt, restore, marker} {
		var failure *delivery.Failure
		if !errors.As(err, &failure) || failure.Code != settled.RecordInvalid {
			t.Error(err)
		}
	}
}

func TestTextIsWrittenAsTheDesktopWritesIt(t *testing.T) {
	data, err := encode(fields{{"notes", "<&>\u2028\u2029\\u2028\"\x01"}, {"none", nil}})
	if want := "{\"notes\":\"<&>\u2028\u2029\\\\u2028\\\"\\u0001\",\"none\":null}\n"; err != nil || string(data) != want {
		t.Errorf("%q, want %q, %v", data, want, err)
	}
}

func (m *settleMachine) service(disk *Repo) *service.Service {
	return m.withUpdates(disk, disk)
}

func (m *settleMachine) withUpdates(disk *Repo, updates repo.SettlementRecords) *service.Service {
	return service.New(service.Dependencies{
		Search: m, Archives: m, Packages: m, Records: disk, Updates: updates, Folders: disk, Processes: m, Image: m, Slot: m, Clock: m, ID: disk.ID,
	})
}

func liveCopy(t *testing.T) (*settleMachine, *Repo, service.UnprepareCommand) {
	t.Helper()
	table := readSettleTable(t)
	for _, row := range table.rows {
		if row.Name != "steps 5 and 6, a preparation with a copy" {
			continue
		}
		folder := newSettleFolder(t, table, row)
		disk := New()
		m := newSettleMachine(row, folder)
		_, running := settleBuild("source")
		_, record, err := disk.Ready(folder.root)
		if err != nil {
			t.Fatal(err)
		}
		cmd := service.UnprepareCommand{Root: folder.root, Slot: settleSlot, Version: running.Version, BuildID: running.BuildID, OperationID: operationID, Record: record.Digest}

		return m, disk, cmd
	}
	t.Fatal("missing preparation fixture")
	return nil, nil, service.UnprepareCommand{}
}

func witnessedCopy(t *testing.T) (*settleMachine, *Repo, service.UnprepareCommand) {
	t.Helper()
	m, disk, cmd := liveCopy(t)
	found, err := disk.Look(filepath.Join(cmd.Root, cmd.OperationID), settled.Copy)
	if err != nil || found == nil {
		t.Fatal(err)
	}
	kept, record, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil {
		t.Fatal(err)
	}
	kept.Staged = &found.Identity
	cmd.Record, err = disk.Keep(cmd.Root, *kept, record.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return m, disk, cmd
}

func TestALiveCommandCannotRemoveALegacyCopy(t *testing.T) {
	m, disk, cmd := liveCopy(t)
	before := m.folder.seen(t)
	got, err := m.service(disk).Unprepare(t.Context(), cmd)
	var failure *delivery.Failure
	if got != nil || !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("%+v %v", got, err)
	}
	sameFolder(t, m.folder.seen(t), before)
}

func TestGivingUpALivePreparationLeavesTheSameArchiveAsAStart(t *testing.T) {
	m, disk, cmd := witnessedCopy(t)
	folder, row := m.folder, m.row
	before := folder.seen(t)
	s := m.service(disk)
	result, err := s.Unprepare(t.Context(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	sameFolder(t, folder.seen(t), folder.left(t, row, before))
	kept, after, err := disk.Ready(folder.root)
	if err != nil || kept == nil || kept.Preparation != nil || result.Record != after.Digest || result.Record == cmd.Record {
		t.Fatalf("%+v %+v %v", kept, result, err)
	}
	if _, err := s.Unprepare(t.Context(), cmd); err == nil {
		t.Error("a repeated request succeeded")
	}
}

func TestALiveRefusalKeepsACopyWhenTheHelperLogAppears(t *testing.T) {
	m, disk, cmd := witnessedCopy(t)
	folder := m.folder
	log := folder.path("operation/" + settled.Log)
	reads := 0
	updates := &afterListing{Repo: disk, listed: func() {
		reads++
		if err := os.WriteFile(log, []byte("started"), 0600); err != nil {
			t.Fatal(err)
		}
	}}
	original := folder.seen(t)
	original[log] = "started"
	var failure *delivery.Failure
	if _, err := m.withUpdates(disk, updates).Unprepare(t.Context(), cmd); !errors.As(err, &failure) || !failure.Unknown || reads != 1 {
		t.Fatalf("reads %d, err %v", reads, err)
	}
	sameFolder(t, folder.seen(t), original)
}

// afterListing changes the directory between the service's observation and
// the removal through its own open descriptor.
type afterListing struct {
	*Repo
	listed func()
}

func (r *afterListing) Entries(root string, op release.Operation) ([]string, error) {
	names, err := r.Repo.Entries(root, op)
	r.listed()
	return names, err
}

func TestARecordReplacedAfterRemovalIsNeverWrittenOver(t *testing.T) {
	for _, step := range []string{"after removal", "after sync"} {
		t.Run(step, func(t *testing.T) {
			m, disk, cmd := witnessedCopy(t)
			folder := m.folder
			replacement := folder.text(t, "ready", "")
			changed := false
			replace := func() error {
				changed = true
				return os.WriteFile(folder.path("ready.json"), replacement, 0600)
			}
			if step == "after removal" {
				unlink := disk.system.unlink
				disk.system.unlink = func(at int, name string, flags int) error {
					if err := unlink(at, name, flags); err != nil {
						return err
					}
					if name == settled.Copy {
						return replace()
					}
					return nil
				}
			} else {
				syncFile := disk.system.sync
				disk.system.sync = func(file *os.File) error {
					if err := syncFile(file); err != nil {
						return err
					}
					if strings.HasPrefix(filepath.Base(file.Name()), readyFile+".") {
						return replace()
					}
					return nil
				}
			}
			got, err := m.service(disk).Unprepare(t.Context(), cmd)
			var failure *delivery.Failure
			if !changed || got != nil || !errors.As(err, &failure) || !failure.Unknown {
				t.Fatalf("%v %+v %v", changed, got, err)
			}
			if data, err := os.ReadFile(folder.path("ready.json")); err != nil || !bytes.Equal(data, replacement) {
				t.Errorf("replaced record changed: %v", err)
			}
			names, err := os.ReadDir(folder.root)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range names {
				if strings.HasPrefix(item.Name(), readyFile+".") {
					t.Errorf("kept temporary record %q", item.Name())
				}
			}
		})
	}
}

// Start with an admitted archive and no operation directory.
func TestPrepareUsesTheVerifiedArchiveOnce(t *testing.T) {
	for _, scenario := range []string{"publish", "helper cleared", "no verification", "changed record", "other slot", "wrong source", "older target", "existing copy", "changed after listing", "replaced root", "replaced operation", "changed bundle"} {
		t.Run(scenario, func(t *testing.T) {
			m, disk, undo := liveCopy(t)
			kept, _, err := disk.Ready(undo.Root)
			if err != nil || kept == nil {
				t.Fatal(err)
			}
			want := *kept.Preparation
			kept.Preparation = nil
			// A confirmed refusal writes helper: null before the next offer.
			kept.Named = scenario == "helper cleared"
			record, err := disk.Keep(undo.Root, *kept, undo.Record)
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "existing copy" {
				if err := os.RemoveAll(m.folder.path("operation")); err != nil {
					t.Fatal(err)
				}
			}
			source, running := settleBuild("source")
			cmd := service.PrepareCommand{
				Root: undo.Root, Slot: undo.Slot, Version: source.Version, BuildID: source.BuildID,
				BuildVersion: running.BuildVersion, Digest: source.Digest, OperationID: undo.OperationID, Record: record,
			}
			s := m.service(disk)
			if scenario == "replaced operation" {
				replaced := false
				s = m.withUpdates(disk, &afterListing{Repo: disk, listed: func() {
					if replaced {
						return
					}
					replaced = true
					path := m.folder.path("operation")
					data := content(t, path, settled.Binding)
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(path, settled.Binding), []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}})
			}
			if scenario == "replaced root" {
				s = m.withUpdates(disk, &afterListing{Repo: disk, listed: func() {
					// A second binding and an identical ready record would
					// pass content checks alone.
					old := undo.Root + "-old"
					if err := os.Rename(undo.Root, old); err != nil {
						t.Fatal(err)
					}
					if err := os.CopyFS(undo.Root, os.DirFS(old)); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(m.folder.path("operation"), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(m.folder.path("operation/"+settled.Binding), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(m.folder.path("ready.json"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(undo.Root, 0700); err != nil {
						t.Fatal(err)
					}
				}})
			}
			if scenario == "changed after listing" {
				s = m.withUpdates(disk, &afterListing{Repo: disk, listed: func() {
					kept.Handle += "-new"
					if _, err := disk.Keep(undo.Root, *kept, record); err != nil {
						t.Fatal(err)
					}
				}})
			}
			manifest, ok := selection.ReadManifest(kept.Manifest, s.Pin)
			if !ok {
				t.Fatal("invalid fixture")
			}
			if err := os.MkdirAll(filepath.Join(m.Root(), "Farol.app"), 0700); err != nil {
				t.Fatal(err)
			}
			if scenario != "no verification" {
				verify := service.VerifyCommand{
					Root: undo.Root, ID: kept.ID, Handle: kept.Handle, Manifest: manifest, Image: delivery.Image{Slot: undo.Slot},
				}
				if _, err := s.Verify(t.Context(), verify); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "changed bundle":
				m.swapped = true
			case "other slot":
				cmd.Slot = "/Applications/Farol.app"
			case "wrong source":
				cmd.Digest = want.Target.Digest
			case "older target":
				cmd.BuildVersion = manifest.BuildVersion
			case "changed record":
				cmd.Record = undo.Record
			}
			before := m.folder.seen(t)
			got, err := s.Prepare(t.Context(), cmd)
			after, current, readErr := disk.Ready(undo.Root)
			if readErr != nil || after == nil {
				t.Fatal(readErr)
			}
			if scenario != "publish" && scenario != "helper cleared" {
				if err == nil || got != nil || after.Preparation != nil {
					t.Fatalf("published %+v, %v", got, err)
				}
				if scenario == "replaced operation" {
					if current.Digest != record || names(t, m.folder.path("operation")) != settled.Binding || !disk.Bound(undo.Root, want, false) {
						t.Fatal("touched another operation")
					}
				} else if scenario == "replaced root" {
					if !disk.Bound(undo.Root, want, false) {
						t.Fatal("missing copied binding")
					}
				} else if scenario == "changed after listing" {
					if after.Handle != kept.Handle {
						t.Fatal("overwrote a different archive")
					}
				} else {
					sameFolder(t, m.folder.seen(t), before)
				}
				return
			}
			if err != nil || got == nil || got.Record != current.Digest || got.Record == record || after.Staged == nil || after.Named || after.Preparation == nil || *after.Preparation != want {
				t.Fatalf("result %+v, error %v, helper field %v, preparation %+v", got, err, after.Named, after.Preparation)
			}
			undo.Record = got.Record
			if _, err := s.Unprepare(t.Context(), undo); err != nil {
				t.Fatal(err)
			}
			cmd.Record = record
			if _, err := s.Prepare(t.Context(), cmd); err == nil {
				t.Fatal("a second copy reused the extraction")
			}
		})
	}
}

// A desktop may be gone while its old writer still drains. Kill the writer
// itself, so no deferred unlock or graceful recovery can make the test pass.
func TestRecoveryExcludesAnEarlierWriterUntilProcessExit(t *testing.T) {
	const key = "FAROL_TEST_DELIVERY_WRITER_ROOT"
	if root := os.Getenv(key); root != "" {
		owner, err := New().Claim(root)
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Release()
		if _, err := os.Stdout.Write([]byte("!")); err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	m, disk, cmd := witnessedCopy(t)
	original := m.folder.seen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, binary, "-test.run=^TestRecoveryExcludesAnEarlierWriterUntilProcessExit$")
	child.Env = append(os.Environ(), key+"="+cmd.Root)
	signal, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	var published [1]byte
	if _, err := io.ReadFull(signal, published[:]); err != nil || published[0] != '!' {
		t.Fatal("writer did not claim the profile", err)
	}
	_, running := settleBuild("source")
	start := service.SettleCommand{Root: cmd.Root, Slot: cmd.Slot, Running: running}
	next := m.service(disk)
	if _, err := next.Settle(ctx, start); err == nil {
		t.Fatal("recovered over a live writer")
	}
	if _, err := next.Unprepare(ctx, cmd); err == nil {
		t.Fatal("undid a live write")
	}
	sameFolder(t, m.folder.seen(t), original)
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil || ctx.Err() != nil {
		t.Fatal("writer did not die by our signal", err)
	}
	if answer, _ := m.start(t, disk); answer != "ready" {
		t.Fatalf("after process death: %s", answer)
	}
	kept, _, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil || kept.Preparation != nil || kept.Operation != nil {
		t.Fatal("a start dispatched the abandoned preparation", err)
	}
}

// A worker that Shutdown cancelled between admission and the lock may
// first get CPU after the new owner has already recovered the profile.
type delayedClaim struct {
	repo.DeliveryFolders
	before func()
}

func (d delayedClaim) Claim(root string) (repo.DeliveryOwner, error) {
	d.before()
	return d.DeliveryFolders.Claim(root)
}

func (d delayedClaim) Recover(ctx context.Context, root string, started *lease.Place) (repo.DeliveryOwner, error) {
	d.before()
	return d.DeliveryFolders.Recover(ctx, root, started)
}

func TestAStoppedWorkerCannotCatchUpAfterRecovery(t *testing.T) {
	m, disk, cmd := witnessedCopy(t)
	old := m.service(disk)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var next map[string]string
	old.Folders = delayedClaim{disk, func() {
		stop()
		if answer, _ := m.start(t, disk); answer != "ready" {
			t.Fatalf("start: %s", answer)
		}
		next = m.folder.seen(t)
	}}
	if _, err := old.Settle(ctx, service.SettleCommand{Root: cmd.Root, Slot: cmd.Slot}); err == nil || next == nil {
		t.Fatal("stale worker read the new start")
	}
	sameFolder(t, m.folder.seen(t), next)
	old.Folders = disk
	if _, err := old.Unprepare(ctx, cmd); err == nil {
		t.Fatal("stale owner was admitted")
	}
	sameFolder(t, m.folder.seen(t), next)
}

func TestAStartCannotUseItsEarlierCleanupInAnotherRoot(t *testing.T) {
	m, disk, cmd := liveCopy(t)
	old := m.service(disk)
	if _, err := old.Cleanup(t.Context(), service.CleanupCommand{Root: cmd.Root}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(cmd.Root, cmd.Root+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cmd.Root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Settle(t.Context(), service.SettleCommand{Root: cmd.Root, Slot: cmd.Slot}); err == nil {
		t.Fatal("the old cleanup admitted a new root")
	}
}

func TestOnlyThePreparedBundleCanBeRemoved(t *testing.T) {
	for _, scenario := range []string{"owned", "absent", "foreign", "link", "writable"} {
		t.Run(scenario, func(t *testing.T) {
			m, disk, cmd := liveCopy(t)
			parent := filepath.Join(cmd.Root, cmd.OperationID)
			path := filepath.Join(parent, settled.Copy)
			found, err := disk.Look(parent, settled.Copy)
			if err != nil || found == nil {
				t.Fatalf("missing copy: %v", err)
			}
			kept, record, err := disk.Ready(cmd.Root)
			if err != nil || kept == nil {
				t.Fatal(err)
			}
			kept.Staged = &found.Identity
			cmd.Record, err = disk.Keep(cmd.Root, *kept, record.Digest)
			if err != nil {
				t.Fatal(err)
			}
			aside := filepath.Join(filepath.Dir(cmd.Root), "original.app")
			switch scenario {
			case "absent", "foreign", "link":
				if err := os.Rename(path, aside); err != nil {
					t.Fatal(err)
				}
				if scenario == "foreign" {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(path, "foreign"), []byte("untouched"), 0600); err != nil {
						t.Fatal(err)
					}
				} else if scenario == "link" {
					if err := os.Symlink(aside, path); err != nil {
						t.Fatal(err)
					}
				}
			case "writable":
				if err := os.Chmod(path, 0775); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(filepath.Join(cmd.Root, readyFile))
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.service(disk).Unprepare(t.Context(), cmd)
			if scenario == "owned" || scenario == "absent" {
				if err != nil {
					t.Fatal(err)
				}
				got, _, err := disk.Ready(cmd.Root)
				if err != nil || got == nil || got.Staged != nil || got.Preparation != nil {
					t.Fatalf("stale proof: %+v %v", got, err)
				}
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("copy remains: %v", err)
				}
				return
			}
			var failure *delivery.Failure
			if !errors.As(err, &failure) || !failure.Unknown {
				t.Fatalf("live: %v", err)
			}
			if outcome, _ := m.start(t, New()); outcome != string(settled.Unavailable) {
				t.Fatalf("startup: %s", outcome)
			}
			after, err := os.ReadFile(filepath.Join(cmd.Root, readyFile))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("ready changed: %v", err)
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatal(err)
			}
			if scenario == "foreign" {
				data, err := os.ReadFile(filepath.Join(path, "foreign"))
				if err != nil || string(data) != "untouched" {
					t.Fatalf("foreign entry changed: %v", err)
				}
			}
		})
	}
}

// Simulate a launch lost before the PID was saved, or after a helper refused
// but before its operation became a preparation again. Boot time is a fixture.
// A command of a running app has its witness from this very boot.
func TestALiveRemovalWantsTheWholeWitness(t *testing.T) {
	_, disk, cmd := witnessedCopy(t)
	kept, _, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil || kept.Staged == nil || kept.Preparation == nil {
		t.Fatalf("preparation: %+v %v", kept, err)
	}
	other := *kept.Staged
	other.Device += "1"
	if err := disk.DropCopy(cmd.Root, *kept.Preparation, false, settled.BeforeDispatch, &other); err == nil {
		t.Fatal("removed a copy on another device")
	}
	if _, err := os.Lstat(filepath.Join(cmd.Root, cmd.OperationID, settled.Copy)); err != nil {
		t.Fatalf("copy: %v", err)
	}
}

func TestDispatchRecoveryKeepsTheBundleWitness(t *testing.T) {
	for _, when := range []string{"before pid", "after refusal"} {
		for _, what := range []string{"owned", "renumbered", "foreign", "stripped"} {
			t.Run(when+"/"+what, func(t *testing.T) {
				m, disk, cmd := liveCopy(t)
				parent := filepath.Join(cmd.Root, cmd.OperationID)
				path := filepath.Join(parent, settled.Copy)
				found, err := disk.Look(parent, settled.Copy)
				if err != nil || found == nil {
					t.Fatalf("missing copy: %v", err)
				}
				kept, record, err := disk.Ready(cmd.Root)
				if err != nil || kept == nil {
					t.Fatal(err)
				}
				kept.Staged = &found.Identity
				if what == "renumbered" {
					// macOS numbered the disk anew when the Mac started.
					before := found.Identity
					before.Device += "1"
					kept.Staged = &before
				}
				kept.Operation, kept.Preparation = kept.Preparation, nil
				if when == "before pid" {
					m.row.Written = "before the boot"
				} else {
					kept.Named = true
					kept.Helper = &release.Helper{PID: helperPID}
					if err := disk.KeepRefusal(cmd.Root, *kept.Operation, settled.NotStarted); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := disk.Keep(cmd.Root, *kept, record.Digest); err != nil {
					t.Fatal(err)
				}
				if what == "stripped" {
					current, at, err := disk.Ready(cmd.Root)
					if err != nil || current == nil || current.Staged == nil {
						t.Fatal("missing initial witness")
					}
					current.Staged = nil
					if _, err := disk.Keep(cmd.Root, *current, at.Digest); err != nil {
						t.Fatal(err)
					}
				}
				if what == "foreign" || what == "stripped" {
					if err := os.Rename(path, filepath.Join(filepath.Dir(cmd.Root), "original.app")); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(path, "foreign"), []byte("untouched"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				outcome, _ := m.start(t, New())
				if what == "owned" || what == "renumbered" {
					if outcome != "ready" {
						t.Fatalf("%s: %s", what, outcome)
					}
					if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("bundle remains: %v", err)
					}
					return
				}
				if outcome != string(settled.Unavailable) {
					t.Fatalf("foreign: %s", outcome)
				}
				data, err := os.ReadFile(filepath.Join(path, "foreign"))
				if err != nil || string(data) != "untouched" {
					t.Fatalf("foreign entry changed: %v", err)
				}
				again, _, err := disk.Ready(cmd.Root)
				if what == "stripped" {
					if err != nil || again == nil || again.Staged != nil {
						t.Fatal("replacement was adopted")
					}
					return
				}
				if err != nil || again == nil || again.Staged == nil || *again.Staged != found.Identity {
					t.Fatalf("lost witness: %+v %v", again, err)
				}
			})
		}
	}
}

func TestRollbackReceiptSurvivesInterruptedReadyRemoval(t *testing.T) {
	table := readSettleTable(t)
	for _, row := range table.rows {
		if row.Name != "rolled back, killed after the journal was settled" {
			continue
		}
		folder := newSettleFolder(t, table, row)
		disk := New()
		kept, record, err := disk.Ready(folder.root)
		if err != nil || kept == nil {
			t.Fatal(err)
		}
		kept.Staged = &delivery.Identity{Device: "1", Inode: "2", Birth: "3"}
		if _, err := disk.Keep(folder.root, *kept, record.Digest); err != nil {
			t.Fatal(err)
		}
		unlink := disk.system.unlink
		cut := false
		disk.system.unlink = func(at int, name string, flags int) error {
			if strings.HasPrefix(name, retirementPrefix) {
				cut = true
				return unix.EIO
			}
			return unlink(at, name, flags)
		}
		answer, _ := newSettleMachine(row, folder).start(t, disk)
		if !cut || !disk.Offered(folder.root) || answer != string(settled.Unavailable) {
			t.Fatalf("did not stop at ready removal: %s", answer)
		}
		for _, want := range []string{"UPDATE_ROLLED_BACK", "idle"} {
			fresh := New()
			receipt, raw, err := fresh.Receipt(folder.root)
			if err != nil || receipt == nil || receipt.Phase != "rolled_back" || bytes.Contains(raw, []byte("stagedIdentity")) {
				t.Fatalf("invalid receipt: %v", err)
			}
			got, _ := newSettleMachine(row, folder).start(t, fresh)
			if got != want || fresh.Offered(folder.root) {
				t.Fatalf("got %s, want %s and no ready", got, want)
			}
		}
		return
	}
	t.Fatal("missing rollback fixture")
}

func TestAllocatePublishesOnlyInANewOwnedDirectory(t *testing.T) {
	source, _ := settleBuild("source")
	target, _ := settleBuild("target")
	op := release.Operation{ID: operationID, Source: source, Target: target}
	for _, scenario := range []string{"private", "shared", "collision", "journal", "cancelled", "lost owner", "sync failed", "replaced", "lost reply"} {
		t.Run(scenario, func(t *testing.T) {
			root, disk := updateRoot(t), New()
			path := filepath.Join(root, op.ID)
			shared := scenario == "shared"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if scenario == "cancelled" {
				cancel()
			}
			if scenario == "collision" || scenario == "journal" {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "journal" {
				if err := os.WriteFile(filepath.Join(path, journalFile), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "sync failed" {
				disk.system.sync = func(*os.File) error { return unix.EIO }
			}
			calls := 0
			current := func() bool {
				calls++
				if scenario == "replaced" && calls == 2 {
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				}
				return !(scenario == "lost owner" && calls == 2 || scenario == "lost reply" && calls == 3)
			}
			_, err := disk.Allocate(ctx, root, op, shared, current)
			success := scenario == "private" || shared
			if (err == nil) != success {
				t.Fatalf("allocation: %v", err)
			}
			if scenario == "cancelled" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("cancelled allocation changed disk")
				}
				return
			}
			if scenario == "journal" {
				if names(t, path) != journalFile || content(t, path, journalFile) != "existing" {
					t.Fatal("changed a journaled operation")
				}
				return
			}
			if success || scenario == "lost reply" {
				if !disk.Bound(root, op, shared) || disk.Bound(root, op, !shared) {
					t.Fatal("wrong binding")
				}
				before := content(t, path, settled.Binding)
				if _, err := disk.Allocate(ctx, root, op, shared, func() bool { return true }); err == nil || content(t, path, settled.Binding) != before {
					t.Fatal("adopted existing operation")
				}
			} else if names(t, path) != "" {
				t.Fatal("published despite loss of ownership")
			}
		})
	}
}

func TestReplacedStagedNameKeepsItsContentsDuringRemoval(t *testing.T) {
	m, disk, cmd := witnessedCopy(t)
	path := filepath.Join(cmd.Root, cmd.OperationID, settled.Copy)
	if err := os.WriteFile(filepath.Join(path, "owned"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	clear := disk.system.clear
	replaced := false
	disk.system.clear = func(held *os.Root, name string) error {
		if !replaced {
			replaced = true
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "owned"), []byte("foreign"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return clear(held, name)
	}
	got, err := m.service(disk).Unprepare(t.Context(), cmd)
	var failure *delivery.Failure
	if !replaced || got != nil || !errors.As(err, &failure) || !failure.Unknown {
		t.Errorf("replacement not fenced: %+v %v", got, err)
	}
	if content(t, path, "owned") != "foreign" {
		t.Fatal("removed foreign data")
	}
	if _, after, err := disk.Ready(cmd.Root); err != nil || after.Digest != cmd.Record {
		t.Fatal("lost preparation", err)
	}
}

func TestWithdrawalDoesNotClearEvidenceWhenTheDirectoryChangesAtUnlink(t *testing.T) {
	for _, step := range []string{"empty replacement", "new log", "changed binding", "new copy"} {
		t.Run(step, func(t *testing.T) {
			m, disk, cmd := witnessedCopy(t)
			parent := filepath.Join(cmd.Root, cmd.OperationID)
			path := filepath.Join(parent, settled.Copy)
			unlink := disk.system.unlink
			changed := false
			disk.system.unlink = func(at int, name string, flags int) error {
				if name != settled.Copy {
					return unlink(at, name, flags)
				}
				changed = true
				if step == "empty replacement" {
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				}
				if err := unlink(at, name, flags); err != nil {
					return err
				}
				switch step {
				case "new log":
					return os.WriteFile(filepath.Join(parent, settled.Log), []byte("started"), 0600)
				case "changed binding":
					return os.WriteFile(filepath.Join(parent, settled.Binding), []byte("changed"), 0600)
				case "new copy":
					return os.Mkdir(path, 0700)
				}
				return nil
			}
			got, err := m.service(disk).Unprepare(t.Context(), cmd)
			var failure *delivery.Failure
			if !changed || got != nil || !errors.As(err, &failure) || !failure.Unknown {
				t.Fatalf("changed operation accepted: %+v %v", got, err)
			}
			if _, after, err := disk.Ready(cmd.Root); err != nil || after.Digest != cmd.Record {
				t.Fatal("lost preparation", err)
			}
		})
	}
}

type measuredSlot func(context.Context, string, release.Build) (bool, error)

func (f measuredSlot) Holds(ctx context.Context, path string, build release.Build) (bool, error) {
	return f(ctx, path, build)
}

// The filesystem and record writes are real. Build measurement is scripted.
func TestDispatchIntentConsumesOnlyTheAdmittedPreparation(t *testing.T) {
	for _, scenario := range []string{"success", "changed bytes", "different directory", "different source", "helper log", "wrong record", "wrong operation", "mode", "missing witness", "restore", "cancel before write", "cancel after rename", "directory sync failure"} {
		t.Run(scenario, func(t *testing.T) {
			m, disk, undo := liveCopy(t)
			kept, record, err := disk.Ready(undo.Root)
			if err != nil || kept == nil {
				t.Fatal(err)
			}
			op := *kept.Preparation
			directory := filepath.Join(undo.Root, op.ID)
			staged := filepath.Join(directory, settled.Copy)
			found, err := disk.Look(directory, settled.Copy)
			if err != nil || found == nil {
				t.Fatal(err)
			}
			if scenario != "missing witness" {
				kept.Staged = &found.Identity
				undo.Record, err = disk.Keep(undo.Root, *kept, record.Digest)
				if err != nil {
					t.Fatal(err)
				}
			}
			cmd := service.DispatchIntentCommand(undo)
			if scenario == "wrong record" {
				cmd.Record = "old"
			}
			if scenario == "wrong operation" {
				cmd.OperationID = earlierID
			}
			before := content(t, cmd.Root, readyFile)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sync := disk.system.sync
			disk.system.sync = func(file *os.File) error {
				if file.Name() == cmd.Root {
					switch scenario {
					case "cancel after rename":
						cancel()
					case "directory sync failure":
						return unix.EIO
					}
				}
				return sync(file)
			}
			s := m.service(disk)
			s.Slot = measuredSlot(func(ctx context.Context, path string, build release.Build) (bool, error) {
				if path == staged {
					if build != op.Target {
						t.Fatal("wrong target")
					}
					return scenario != "changed bytes", nil
				}
				if path != cmd.Slot || build != op.Source {
					t.Fatal("wrong source")
				}
				switch scenario {
				case "cancel before write":
					cancel()
				case "different directory":
					if err := os.Rename(staged, staged+".aside"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(staged, 0700); err != nil {
						t.Fatal(err)
					}
				case "helper log":
					if err := os.WriteFile(filepath.Join(directory, settled.Log), nil, 0600); err != nil {
						t.Fatal(err)
					}
				case "mode":
					if err := os.Chmod(staged, 0775); err != nil {
						t.Fatal(err)
					}
				case "restore":
					if err := os.WriteFile(filepath.Join(cmd.Root, restoreFile), []byte("null"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return scenario != "different source", nil
			})
			got, err := s.DispatchIntent(ctx, cmd)
			lost := scenario == "cancel after rename" || scenario == "directory sync failure"
			if !lost && scenario != "success" {
				if err == nil || got != nil || content(t, cmd.Root, readyFile) != before {
					t.Fatalf("unexpected intent: %+v %v", got, err)
				}
				return
			}
			after, written, readErr := disk.Ready(cmd.Root)
			if lost {
				var failure *delivery.Failure
				if got != nil || !errors.As(err, &failure) || !failure.Unknown {
					t.Fatalf("lost response authorized dispatch: %+v %v", got, err)
				}
			} else if err != nil || got == nil || got.Record != written.Digest {
				t.Fatalf("wrong record: %+v %v", got, err)
			}
			if readErr != nil || after == nil || after.Operation == nil || *after.Operation != op || after.Preparation != nil || after.Staged == nil || *after.Staged != found.Identity {
				t.Fatalf("intent: %+v %v %v", got, err, readErr)
			}
			if _, err := s.DispatchIntent(t.Context(), cmd); err == nil {
				t.Fatal("repeated intent")
			}
			if _, err := s.Unprepare(t.Context(), undo); err == nil {
				t.Fatal("withdrew dispatch")
			}
		})
	}
}

func TestSavedLaunchRefusalHoldsOnlyTheSameTargetAcrossStarts(t *testing.T) {
	for _, step := range []string{"before withdrawal", "ready", "another target", "helper refused"} {
		t.Run(step, func(t *testing.T) {
			m, disk, cmd := liveCopy(t)
			kept, record, err := disk.Ready(cmd.Root)
			if err != nil || kept == nil {
				t.Fatal(err)
			}
			op := *kept.Preparation
			found, err := disk.Look(filepath.Join(cmd.Root, cmd.OperationID), settled.Copy)
			if err != nil || found == nil {
				t.Fatal(err)
			}
			kept.Staged = &found.Identity
			kept.Named = true
			if _, err := disk.Keep(cmd.Root, *kept, record.Digest); err != nil {
				t.Fatal(err)
			}
			code, want := "helper_spawn_failed", string(settled.HelperNotStarted)
			switch step {
			case "another target":
				op.Target.BuildID = op.Source.BuildID
				want = ""
			case "helper refused":
				code, want = "process_identity", ""
			}
			if step != "before withdrawal" {
				if answer, block := m.start(t, New()); answer != "ready" || block != "" {
					t.Fatalf("initial withdrawal: %s %s", answer, block)
				}
			}
			if err := disk.KeepRefusal(cmd.Root, op, code); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				answer, block := newSettleMachine(m.row, m.folder).start(t, New())
				if answer != "ready" || block != want {
					t.Fatalf("fresh start: %s %q, want ready %q", answer, block, want)
				}
			}
		})
	}
}

func TestLaunchRefusalWithoutACompletedWithdrawalDoesNotProveExit(t *testing.T) {
	m, disk, cmd := liveCopy(t)
	kept, record, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil {
		t.Fatal(err)
	}
	found, err := disk.Look(filepath.Join(cmd.Root, cmd.OperationID), settled.Copy)
	if err != nil || found == nil {
		t.Fatal(err)
	}
	kept.Staged = &found.Identity
	kept.Operation, kept.Preparation = kept.Preparation, nil
	if _, err := disk.Keep(cmd.Root, *kept, record.Digest); err != nil {
		t.Fatal(err)
	}
	if err := disk.KeepRefusal(cmd.Root, *kept.Operation, "helper_spawn_failed"); err != nil {
		t.Fatal(err)
	}
	before := m.folder.seen(t)
	for range 2 {
		if got, _ := newSettleMachine(m.row, m.folder).start(t, New()); got != string(settled.HelperUnconfirmed) {
			t.Fatalf("unproven helper exit: %s", got)
		}
		sameFolder(t, m.folder.seen(t), before)
	}
	m.row.Written = "before the boot"
	if got, block := m.start(t, New()); got != "ready" || block != string(settled.HelperNotStarted) {
		t.Fatalf("prior boot: %s %q", got, block)
	}
}

func TestWithdrawRefusalRequiresExactEvidence(t *testing.T) {
	for _, scenario := range []string{
		"no process", "exited process with log", "changed ready", "missing refusal",
		"different refusal", "different operation refusal", "foreign staged", "missing witness",
		"log without process", "journal", "wrong source", "wrong binding", "missing pid", "live process", "missing start",
	} {
		t.Run(scenario, func(t *testing.T) {
			m, disk, cmd := witnessedCopy(t)
			kept, record, err := disk.Ready(cmd.Root)
			if err != nil || kept == nil || kept.Preparation == nil || kept.Staged == nil {
				t.Fatal("missing preparation evidence", err)
			}
			kept.Operation, kept.Preparation = kept.Preparation, nil
			reason := "helper_spawn_failed"
			if scenario == "exited process with log" || scenario == "missing pid" || scenario == "live process" || scenario == "missing start" {
				reason = "process_identity"
				kept.Named = true
				if scenario != "missing pid" {
					kept.Helper = &release.Helper{PID: helperPID, ProcessStart: "start"}
					if scenario == "live process" {
						m.row.Helper = "alive"
					}
					if scenario == "missing start" {
						kept.Helper.ProcessStart = ""
					}
				}
			}
			if scenario == "missing witness" {
				kept.Staged = nil
			}
			cmd.Record, err = disk.Keep(cmd.Root, *kept, record.Digest)
			if err != nil {
				t.Fatal(err)
			}
			refusalOp := *kept.Operation
			refusalReason := reason
			if scenario == "different refusal" {
				refusalReason = "process_identity"
			}
			if scenario == "different operation refusal" {
				refusalOp.Target, _ = settleBuild("other")
			}
			if scenario != "missing refusal" {
				if err := disk.KeepRefusal(cmd.Root, refusalOp, refusalReason); err != nil {
					t.Fatal(err)
				}
			}
			parent := filepath.Join(cmd.Root, cmd.OperationID)
			path := filepath.Join(parent, settled.Copy)
			switch scenario {
			case "changed ready":
				changed, current, err := disk.Ready(cmd.Root)
				if err != nil || changed == nil {
					t.Fatal(err)
				}
				changed.Handle += "-different"
				if _, err := disk.Keep(cmd.Root, *changed, current.Digest); err != nil {
					t.Fatal(err)
				}
			case "foreign staged":
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "foreign"), []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
			case "log without process", "exited process with log":
				if err := os.WriteFile(filepath.Join(parent, settled.Log), []byte("helper log"), 0600); err != nil {
					t.Fatal(err)
				}
			case "journal":
				if err := os.WriteFile(filepath.Join(parent, journalFile), []byte("journal"), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong source":
				cmd.BuildID = strings.Repeat("9", 64)
			case "wrong binding":
				if err := os.WriteFile(filepath.Join(parent, settled.Binding), []byte("other binding"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := m.folder.seen(t)
			status := "not_started"
			if kept.Named {
				status = "refused"
			}
			request := service.WithdrawRefusalCommand{UnprepareCommand: cmd, Reason: reason, Status: status}
			got, err := m.service(disk).WithdrawRefusal(t.Context(), request)
			if scenario == "no process" || scenario == "exited process with log" {
				if err != nil || got == nil || got.Record == "" || got.Record == cmd.Record {
					t.Fatalf("withdrawal: %+v %v", got, err)
				}
				after, current, err := disk.Ready(cmd.Root)
				if err != nil || after == nil || current.Digest != got.Record || after.Operation != nil || after.Preparation != nil || after.Staged != nil {
					t.Fatalf("remaining ready: %+v %v", after, err)
				}
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("staged copy remains: %v", err)
				}
				completed := m.folder.seen(t)
				if again, err := m.service(disk).WithdrawRefusal(t.Context(), request); err == nil || again != nil {
					t.Fatalf("replayed withdrawal: %+v %v", again, err)
				}
				sameFolder(t, m.folder.seen(t), completed)
				return
			}
			var failure *delivery.Failure
			if got != nil || !errors.As(err, &failure) || !failure.Unknown {
				t.Fatalf("unproved withdrawal: %+v %v", got, err)
			}
			sameFolder(t, m.folder.seen(t), before)
		})
	}
}

func TestWithdrawRefusalUnknownIsNotReplayed(t *testing.T) {
	m, disk, cmd := witnessedCopy(t)
	kept, record, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil || kept.Preparation == nil {
		t.Fatal(err)
	}
	kept.Operation, kept.Preparation = kept.Preparation, nil
	cmd.Record, err = disk.Keep(cmd.Root, *kept, record.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.KeepRefusal(cmd.Root, *kept.Operation, "helper_spawn_failed"); err != nil {
		t.Fatal(err)
	}
	disk.system.sync = func(*os.File) error { return unix.EIO }
	request := service.WithdrawRefusalCommand{UnprepareCommand: cmd, Reason: "helper_spawn_failed", Status: "not_started"}
	got, err := m.service(disk).WithdrawRefusal(t.Context(), request)
	var failure *delivery.Failure
	if got != nil || !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("lost outcome: %+v %v", got, err)
	}
	// The caller must reconcile an unknown effect; this test deliberately does not replay it.
}

func dispatchForSpawn(t *testing.T) (*settleMachine, *Repo, service.UnprepareCommand) {
	t.Helper()
	m, disk, cmd := witnessedCopy(t)
	kept, record, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil || kept.Preparation == nil {
		t.Fatalf("preparation: %+v %v", kept, err)
	}
	kept.Operation, kept.Preparation = kept.Preparation, nil
	cmd.Record, err = disk.Keep(cmd.Root, *kept, record.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return m, disk, cmd
}

func TestRecordSpawnPersistsPIDThenProcessStart(t *testing.T) {
	m, disk, cmd := dispatchForSpawn(t)
	s := m.service(disk)
	first, err := s.RecordSpawn(t.Context(), service.RecordSpawnCommand{UnprepareCommand: cmd, PID: helperPID})
	if err != nil || first == nil || first.Record == "" || first.Record == cmd.Record {
		t.Fatalf("record pid: %+v %v", first, err)
	}
	kept, record, err := disk.Ready(cmd.Root)
	if err != nil || kept == nil || !kept.Named || kept.Helper == nil || kept.Helper.PID != helperPID || kept.Helper.ProcessStart != "" || record.Digest != first.Record {
		t.Fatalf("pid record: %+v %+v %v", kept, record, err)
	}
	cmd.Record = first.Record
	start := strings.Repeat("é", 128)
	second, err := s.RecordSpawn(t.Context(), service.RecordSpawnCommand{UnprepareCommand: cmd, PID: helperPID, ProcessStart: start})
	if err != nil || second == nil || second.Record == "" || second.Record == cmd.Record {
		t.Fatalf("record start: %+v %v", second, err)
	}
	kept, record, err = disk.Ready(cmd.Root)
	if err != nil || kept == nil || kept.Helper == nil || kept.Helper.PID != helperPID || kept.Helper.ProcessStart != start || record.Digest != second.Record {
		t.Fatalf("start record: %+v %+v %v", kept, record, err)
	}
}

func TestRecordSpawnRejectsUnprovedTransitions(t *testing.T) {
	for _, scenario := range []string{"duplicate pid", "duplicate start", "different pid", "changed ready", "foreign staged", "journal", "pid too small", "pid too large", "missing witness", "start too long", "start before pid"} {
		t.Run(scenario, func(t *testing.T) {
			m, disk, cmd := dispatchForSpawn(t)
			s := m.service(disk)
			request := service.RecordSpawnCommand{UnprepareCommand: cmd, PID: helperPID}
			switch scenario {
			case "duplicate pid", "duplicate start", "different pid":
				first, err := s.RecordSpawn(t.Context(), request)
				if err != nil || first == nil {
					t.Fatalf("first record: %+v %v", first, err)
				}
				request.Record = first.Record
				if scenario == "different pid" {
					request.PID++
					request.ProcessStart = "start"
				}
				if scenario == "duplicate start" {
					request.ProcessStart = "start"
					second, err := s.RecordSpawn(t.Context(), request)
					if err != nil || second == nil {
						t.Fatalf("start record: %+v %v", second, err)
					}
					request.Record = second.Record
				}
			case "changed ready", "missing witness":
				kept, record, err := disk.Ready(cmd.Root)
				if err != nil || kept == nil {
					t.Fatal(err)
				}
				if scenario == "changed ready" {
					kept.Handle += "-different"
				} else {
					kept.Staged = nil
				}
				updated, err := disk.Keep(cmd.Root, *kept, record.Digest)
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "missing witness" {
					request.Record = updated
				}
			case "foreign staged":
				path := filepath.Join(cmd.Root, cmd.OperationID, settled.Copy)
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "journal":
				if err := os.WriteFile(filepath.Join(cmd.Root, cmd.OperationID, journalFile), []byte("journal"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pid too small":
				request.PID = 1
			case "pid too large":
				request.PID = 9007199254740992
			case "start too long":
				request.ProcessStart = strings.Repeat("é", 129)
			case "start before pid":
				request.ProcessStart = "start"
			}
			before := m.folder.seen(t)
			got, err := s.RecordSpawn(t.Context(), request)
			if got != nil || err == nil {
				t.Fatalf("unproved transition: %+v %v", got, err)
			}
			sameFolder(t, m.folder.seen(t), before)
		})
	}
}

func TestRecordSpawnSyncFailureIsUnknown(t *testing.T) {
	m, disk, cmd := dispatchForSpawn(t)
	disk.system.sync = func(*os.File) error { return unix.EIO }
	got, err := m.service(disk).RecordSpawn(t.Context(), service.RecordSpawnCommand{UnprepareCommand: cmd, PID: helperPID})
	var failure *delivery.Failure
	if got != nil || !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("sync outcome: %+v %v", got, err)
	}
}

// Legacy records remain readable, but cannot prove ownership of a present copy.
func TestStartupCopyWithoutWitness(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(strconv.FormatBool(present), func(t *testing.T) {
			_, disk, cmd := witnessedCopy(t)
			kept, _, err := disk.Ready(cmd.Root)
			if err != nil || kept == nil || kept.Preparation == nil {
				t.Fatalf("preparation: %+v %v", kept, err)
			}
			path := filepath.Join(cmd.Root, cmd.OperationID, settled.Copy)
			if present {
				if err := os.WriteFile(filepath.Join(path, "sentinel"), []byte("preserve"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			err = disk.DropCopy(cmd.Root, *kept.Preparation, false, settled.AtStartup, nil)
			if present {
				if err == nil {
					t.Fatal("removed a copy without a witness")
				}
				data, readErr := os.ReadFile(filepath.Join(path, "sentinel"))
				if readErr != nil || string(data) != "preserve" {
					t.Fatalf("sentinel changed: %q %v", data, readErr)
				}
			} else if err != nil {
				t.Fatalf("absent copy: %v", err)
			}
		})
	}
}

func TestRetireOnlyTheAdmittedRecoveryRecord(t *testing.T) {
	for _, name := range []string{restoreFile, readyFile} {
		for _, when := range []string{"before", "displace", "after", "exact"} {
			t.Run(name+"/"+when, func(t *testing.T) {
				root := updateRoot(t)
				disk := New()
				owner, err := disk.Claim(root)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if owner != nil {
						owner.Release()
					}
				}()
				path := filepath.Join(root, name)
				original := []byte("original")
				other := []byte("replacement")
				write := func(data []byte) {
					t.Helper()
					if err := os.WriteFile(path+".temp", data, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(path+".temp", path); err != nil {
						t.Fatal(err)
					}
				}
				write(original)
				drop := disk.DropRestore
				if name == readyFile {
					drop = disk.DropReady
				}
				if when == "before" {
					write(other)
				}
				move := disk.system.exclusive
				disk.system.exclusive = func(fd int, from, to string) error {
					if from == name && when == "displace" {
						write(other)
					}
					err := move(fd, from, to)
					if err == nil && from == name && when == "after" {
						write(other)
					}
					return err
				}
				err = drop(root, digestOf(original), owner)
				got, readErr := os.ReadFile(path)
				if when == "exact" {
					if err != nil || !errors.Is(readErr, os.ErrNotExist) {
						t.Fatal(err, readErr)
					}
				} else if err == nil || readErr != nil || !bytes.Equal(got, other) {
					t.Fatal("lost replacement", err, readErr, string(got))
				}
				if when == "after" {
					owner.Release()
					owner = nil
					if next, err := New().Claim(root); err == nil {
						next.Release()
						t.Fatal("unresolved retirement accepted on restart")
					}
				}
			})
		}
	}
}
