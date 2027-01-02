//go:build darwin || linux

package mutation

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/history"
)

type historyCorpus struct {
	name      string
	selection SettledSelection
	entries   []settledBytes
}

func historyKind(entry settledBytes, kind string) bool {
	return bytes.Contains(entry.raw, []byte(`"kind":"`+kind+`"`))
}

// historyCorpora builds one valid store under the old walls and the single-fault
// variants a qualifier must tell apart: every cross-record check has a case.
func historyCorpora(t *testing.T) []historyCorpus {
	t.Helper()
	selection, base := settledHistoryFixture(t, 60)
	clone := func() []settledBytes {
		entries := make([]settledBytes, len(base))
		for n, entry := range base {
			entries[n] = settledBytes{
				key: entry.key,
				raw: bytes.Clone(entry.raw),
			}
		}
		return entries
	}
	indexes := func(entries []settledBytes, kind string) []int {
		var found []int
		for n, entry := range entries {
			if historyKind(entry, kind) {
				found = append(found, n)
			}
		}
		return found
	}
	corpora := []historyCorpus{{"valid", selection, clone()}}
	// Records of the removed self-test are passed over.
	corpora = append(corpora, historyCorpus{"valid-retired", selection, append(clone(), retiredRecords(t)...)})
	entries := clone()
	corpora = append(corpora, historyCorpus{"unsettled-write", selection, append(entries, unsettledWrite(t))})
	foreign := selection
	foreign.OwnerID = "other-owner"
	corpora = append(corpora, historyCorpus{"foreign-selection", foreign, clone()})

	entries = clone()
	chunk := indexes(entries, "workspace_connector_process_output")[0]
	entries[chunk].raw = bytes.Replace(entries[chunk].raw, []byte(`"data":"`), []byte(`"data":"A`), 1)
	corpora = append(corpora, historyCorpus{"chunk-altered", selection, entries})

	entries = clone()
	chunk = indexes(entries, "workspace_connector_process_output")[0]
	corpora = append(corpora, historyCorpus{"chunk-missing", selection, slices.Delete(entries, chunk, chunk+1)})

	entries = clone()
	terminal := indexes(entries, "workspace_connector_process_terminal")[0]
	corpora = append(corpora, historyCorpus{"terminal-missing", selection, slices.Delete(entries, terminal, terminal+1)})

	entries = clone()
	chunks := indexes(entries, "workspace_connector_process_output")
	entries[chunks[0]].raw, entries[chunks[len(chunks)-1]].raw = entries[chunks[len(chunks)-1]].raw, entries[chunks[0]].raw
	corpora = append(corpora, historyCorpus{"chunks-swapped", selection, entries})

	entries = clone()
	entries = append(entries, settledBytes{
		key: strings.Repeat("a", 64) + ".json",
		raw: []byte(`{"schemaVersion":9,"kind":"unknown","record":{}}`),
	})
	corpora = append(corpora, historyCorpus{"unknown-kind", selection, entries})

	entries = clone()
	reservation := indexes(entries, "workspace_connector_process")[0]
	entries[reservation].raw = []byte(`not json`)
	corpora = append(corpora, historyCorpus{"malformed", selection, entries})
	return corpora
}

func verdict(unknown bool, err error) string {
	if err != nil {
		return fmt.Sprintf("unknown=%v err=%s", unknown, err)
	}
	return fmt.Sprintf("unknown=%v ok", unknown)
}

// The qualifier reaches the verdict of the frozen one-pass original on every
// corpus, in every order its records may arrive in.
func TestHistoryQualifierMatchesOnePassOriginalInAnyOrder(t *testing.T) {
	for _, corpus := range historyCorpora(t) {
		t.Run(corpus.name, func(t *testing.T) {
			ctx := context.Background()
			want := verdict(legacyQualifyFreshProcessHistory(ctx, corpus.entries, corpus.selection, len(corpus.entries)))
			orders := [][]settledBytes{slices.Clone(corpus.entries)}
			sorted := slices.Clone(corpus.entries)
			sort.Slice(sorted, func(i, j int) bool { return sorted[i].key < sorted[j].key })
			reversed := slices.Clone(sorted)
			slices.Reverse(reversed)
			orders = append(orders, sorted, reversed)
			random := rand.New(rand.NewSource(7))
			for n := 0; n < 20; n++ {
				shuffled := slices.Clone(corpus.entries)
				random.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
				orders = append(orders, shuffled)
			}
			for n, order := range orders {
				got := verdict(qualifyProcessHistoryBoundedContext(ctx, order, corpus.selection, len(order)))
				if got != want {
					t.Fatalf("order %d: got %q, one pass gave %q", n, got, want)
				}
			}
			valid := strings.HasPrefix(corpus.name, "valid")
			if valid && want != "unknown=false ok" || corpus.name == "unsettled-write" && want != "unknown=true ok" ||
				!valid && corpus.name != "unsettled-write" && !strings.Contains(want, "COMPUTER_MUTATION_STORE_NOT_PRESERVED") {
				t.Fatalf("corpus %s reached an unexpected original verdict: %s", corpus.name, want)
			}
		})
	}
}

// On a real store under the old walls the streaming inspection reaches the
// verdict of the frozen one-pass original on every qualifier corpus, and
// refuses the faults that only a real directory has.
func TestFreshInspectionMatchesOnePassOriginalUnderOldWalls(t *testing.T) {
	type damage struct {
		name  string
		want  string
		apply func(t *testing.T, mutations string, entries []settledBytes)
	}
	const unobservable = "unknown=false err=COMPUTER_MUTATION_STORE_UNAVAILABLE"
	damages := []damage{
		{"stage-file", "unknown=false err=COMPUTER_MUTATION_STORE_NOT_SETTLED", func(t *testing.T, mutations string, _ []settledBytes) {
			write(t, filepath.Join(mutations, "."+strings.Repeat("a", 64)+".json.tmp-1"), []byte("x"), 0600)
		}},
		{"group-readable-record", unobservable, func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Chmod(filepath.Join(mutations, entries[0].key), 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty-record", unobservable, func(t *testing.T, mutations string, entries []settledBytes) {
			write(t, filepath.Join(mutations, entries[0].key), nil, 0600)
		}},
		{"symlink-record", unobservable, func(t *testing.T, mutations string, entries []settledBytes) {
			path := filepath.Join(mutations, entries[0].key)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(entries[1].key, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory-record", unobservable, func(t *testing.T, mutations string, entries []settledBytes) {
			path := filepath.Join(mutations, entries[0].key)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard-linked-record", unobservable, func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Link(filepath.Join(mutations, entries[0].key), filepath.Join(mutations, "..", "second-link")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, corpus := range historyCorpora(t) {
		t.Run(corpus.name, func(t *testing.T) {
			want := verdict(legacyQualifyFreshProcessHistory(context.Background(), corpus.entries, corpus.selection, len(corpus.entries)))
			compareStores(t, corpus.selection, corpus.entries, nil, want)
		})
	}
	selection, base := settledHistoryFixture(t, 60)
	for _, d := range damages {
		t.Run(d.name, func(t *testing.T) {
			compareStores(t, selection, base, d.apply, d.want)
		})
	}
}

func write(t *testing.T, path string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
}

func compareStores(t *testing.T, selection SettledSelection, entries []settledBytes, apply func(*testing.T, string, []settledBytes), want string) {
	t.Helper()
	root := settledNativeFixtureForRecords(t, entries)
	if apply != nil {
		apply(t, filepath.Join(root.Path, "mutations"), entries)
	}
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before := settledNativeSnapshot(t, root.Path)
	got := verdict(r.InspectFreshProcesses(context.Background(), selection))
	if got != want {
		t.Fatalf("streaming gave %q, want %q", got, want)
	}
	settledNativePreserved(t, root.Path, before)
}

func listNames(t *testing.T, mutations string) []string {
	t.Helper()
	dir, err := os.Open(mutations)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// placeStage adds a leftover writer stage file that the directory lists before
// target (stageBefore) or after it, trying names until the listing agrees. The
// test skips on a volume whose enumeration order cannot give that placement.
func placeStage(t *testing.T, mutations, target string, stageBefore bool) {
	t.Helper()
	for n := 0; n < 4096; n++ {
		path := filepath.Join(mutations, fmt.Sprintf(".%s.json.tmp-%d", strings.Repeat("a", 64), n))
		write(t, path, []byte("x"), 0600)
		listed := listNames(t, mutations)
		if (slices.Index(listed, filepath.Base(path)) < slices.Index(listed, target)) == stageBefore {
			return
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Skipf("this volume lists no candidate stage file name on the wanted side of %s", target)
}

// With more than one fault in a store a start refuses in
// a fixed order: a name that is not a record key first, then a record that
// cannot be observed, then a record that fails qualification. The streaming
// inspection gives the same code whichever fault the directory's own listing
// reaches first, so each pair is built in both listing orders.
func TestFreshInspectionRefusalCodeParityUnderMultipleFaults(t *testing.T) {
	selection, base := settledHistoryFixture(t, 60)
	malform := func(t *testing.T, mutations, key string) {
		write(t, filepath.Join(mutations, key), []byte(`{"schemaVersion":`), 0600)
	}
	unobservable := func(t *testing.T, mutations, key string) {
		if err := os.Chmod(filepath.Join(mutations, key), 0640); err != nil {
			t.Fatal(err)
		}
	}
	target := base[0].key
	cases := []struct {
		name string
		want string
		run  func(t *testing.T, mutations string, stageFirst bool)
	}{
		{"stage-file-and-malformed-record", "COMPUTER_MUTATION_STORE_NOT_SETTLED", func(t *testing.T, mutations string, stageFirst bool) {
			malform(t, mutations, target)
			placeStage(t, mutations, target, stageFirst)
		}},
		{"stage-file-and-unobservable-record", "COMPUTER_MUTATION_STORE_NOT_SETTLED", func(t *testing.T, mutations string, stageFirst bool) {
			unobservable(t, mutations, target)
			placeStage(t, mutations, target, stageFirst)
		}},
		{"unobservable-record-and-malformed-record", "COMPUTER_MUTATION_STORE_UNAVAILABLE", func(t *testing.T, mutations string, malformedFirst bool) {
			listed := listNames(t, mutations)
			first, last := listed[0], listed[len(listed)-1]
			if !malformedFirst {
				first, last = last, first
			}
			malform(t, mutations, first)
			unobservable(t, mutations, last)
		}},
	}
	for _, c := range cases {
		for _, firstFault := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/first-listed=%v", c.name, firstFault), func(t *testing.T) {
				root := settledNativeFixtureForRecords(t, base)
				c.run(t, filepath.Join(root.Path, "mutations"), firstFault)
				r, err := New(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				_, newErr := r.InspectFreshProcesses(context.Background(), selection)
				code(t, newErr, c.want)
			})
		}
	}
}

// The names are checked before the selection, as the original did: a stage file
// refuses as not settled even when the selection is invalid, and an invalid
// selection on a clean store (empty included) refuses as not preserved.
func TestFreshInspectionChecksNamesBeforeSelection(t *testing.T) {
	_, base := settledHistoryFixture(t, 30)
	invalid := SettledSelection{
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	cases := []struct {
		name    string
		entries []settledBytes
		stage   bool
		want    string
	}{
		{"stage-file", base, true, "COMPUTER_MUTATION_STORE_NOT_SETTLED"},
		{"clean-store", base, false, "COMPUTER_MUTATION_STORE_NOT_PRESERVED"},
		{"empty-store", nil, false, "COMPUTER_MUTATION_STORE_NOT_PRESERVED"},
		{"empty-store-stage-file", nil, true, "COMPUTER_MUTATION_STORE_NOT_SETTLED"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := settledNativeFixtureForRecords(t, c.entries)
			if c.stage {
				write(t, filepath.Join(root.Path, "mutations", "."+strings.Repeat("a", 64)+".json.tmp-1"), []byte("x"), 0600)
			}
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			_, newErr := r.InspectFreshProcesses(context.Background(), invalid)
			code(t, newErr, c.want)
		})
	}
}

// A cancellation after qualification must not lose the one UNKNOWN bit: the
// caller still sees it next to the refusal.
func TestFreshStreamLateCancellationKeepsUnknown(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 90)
	entries = append(entries, unsettledWrite(t))
	r, root := freshStoreOver(t, selection, entries)
	before := settledNativeSnapshot(t, root.Path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unknown, err := r.inspectProcessHistoryStream(ctx, selection, cancel)
	if err == nil || !unknown {
		t.Fatalf("late cancellation lost UNKNOWN: unknown=%v err=%v", unknown, err)
	}
	settledNativePreserved(t, root.Path, before)
}

// A record replaced between qualification and the final recheck gives
// UNAVAILABLE, and the replacement is left exactly as found.
func TestFreshStreamReplacementBeforeRecheckRefuses(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 90)
	r, root := freshStoreOver(t, selection, entries)
	path := filepath.Join(root.Path, "mutations", entries[10].key)
	var after map[string]settledNativeOriginal
	unknown, err := r.inspectProcessHistoryStream(context.Background(), selection, func() {
		replacement := filepath.Join(root.Path, "replacement")
		write(t, replacement, entries[10].raw, 0600)
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
		after = settledNativeSnapshot(t, root.Path)
	})
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if unknown {
		t.Fatal("settled history reported unknown")
	}
	settledNativePreserved(t, root.Path, after)
}

// The inspection borrows the writer's lock and never releases or takes another.
func TestFreshStreamKeepsTheWriterLock(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 30)
	r, root := freshStoreOver(t, selection, entries)
	if _, err := r.InspectFreshProcesses(context.Background(), selection); err != nil {
		t.Fatal(err)
	}
	if other, err := New(context.Background(), root); err == nil {
		if other != nil {
			_ = other.Close()
		}
		t.Fatal("the inspection released the writer lock")
	}
}

// The inspection keeps state, not records. After a stream of 24 MiB of output
// records and a full collection, what is still live is far below the size of
// the store. The qualifier and the stamps are held to the end so the
// measurement is of exactly what the inspection retains, and it does not depend
// on when the collector happens to run.
func TestStreamRetainsStateNotRecordBytes(t *testing.T) {
	selection, entries, total := largeOutputTerminals(t, 24<<20)
	root := settledNativeFixtureForRecords(t, entries)
	files := len(entries)
	entries = nil
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	d, err := r.borrowDisk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	o := &disk.NativeSettledObservation{
		D:   d,
		Ctx: context.Background(),
	}
	q, err := history.NewHistoryQualifier(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	if err := o.StreamNames(); err != nil {
		t.Fatal(err)
	}
	stamps, err := o.StreamRecords(func(key string, raw []byte) disk.RecordStep {
		return func() error { return q.Read(key, raw)() }
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var live runtime.MemStats
	runtime.ReadMemStats(&live)
	if grown := int64(live.HeapAlloc) - int64(base.HeapAlloc); grown > total/32 {
		t.Fatalf("%d bytes stay live after streaming %d files totalling %d bytes", grown, files, total)
	}
	unknown, err := q.Finish()
	runtime.KeepAlive(stamps)
	if err != nil || unknown {
		t.Fatalf("unknown=%v err=%v", unknown, err)
	}
}

// The names the journal and its directory use for the writer lock and for what
// is set aside.
const (
	writerName   = ".mutation-writer.lock"
	asideName    = "computer-leftovers"
	earlierAside = "mutations-leftovers"
)

const leftoverSuffix = ".tmp-0011223344556677"

// killedStore is a store whose writer is gone: one admitted operation whose
// outcome was never published, under the key a leftover of it carries.
type killedStore struct {
	root      Root
	selection SettledSelection
	prepared  *mutation.State
	key       string
	raw       []byte
}

// installedStore is an empty journal whose Computer root lies under the given
// directories of a private parent. The product's is state/go-core/computer.
func installedStore(t *testing.T, names ...string) Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append(names, "mutations") {
		path = filepath.Join(path, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path = filepath.Dir(path)
	write(t, filepath.Join(path, writerName), nil, 0600)
	var found unix.Stat_t
	if err := unix.Lstat(path, &found); err != nil {
		t.Fatal(err)
	}
	return Root{
		Path:     path,
		Device:   uint64(found.Dev),
		Inode:    found.Ino,
		OwnerUID: found.Uid,
	}
}

func killed(t *testing.T) *killedStore {
	t.Helper()
	_, _, prepared := connectorV3Fixture(t)
	root := installedStore(t, "state", "go-core", "computer")
	raw, err := document.Encode(prepared)
	if err != nil {
		t.Fatal(err)
	}
	key, err := document.RecordKey(prepared.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	id := prepared.Binding().Identity
	return &killedStore{
		root: root,
		selection: SettledSelection{
			OwnerID:    id.OwnerID,
			ProfileID:  id.ProfileID,
			ComputerID: id.ComputerID,
		},
		prepared: prepared,
		key:      key,
		raw:      raw,
	}
}

func (s *killedStore) journal(name string) string {
	return filepath.Join(s.root.Path, "mutations", name)
}

// state is the desktop's state directory, two above the Computer root.
func (s *killedStore) state() string { return filepath.Dir(filepath.Dir(s.root.Path)) }

func (s *killedStore) directory() string {
	return filepath.Join(s.state(), asideName)
}

func (s *killedStore) aside(name string) string {
	return filepath.Join(s.directory(), name)
}

func (s *killedStore) stage() string { return "." + s.key + leftoverSuffix }

func (s *killedStore) publish(t *testing.T) {
	t.Helper()
	write(t, s.journal(s.key), s.raw, 0600)
}

// freshStart is the next engine: it takes the writer lock and reads the
// history a fresh session starts over.
func (s *killedStore) freshStart(t *testing.T) (*Repo, error) {
	t.Helper()
	r, err := New(context.Background(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	_, err = r.FreshHistory(context.Background(), true, s.selection)
	return r, err
}

func (s *killedStore) starts(t *testing.T) *Repo {
	t.Helper()
	r, err := s.freshStart(t)
	if err != nil {
		t.Fatalf("the fresh start refused: %v", err)
	}
	return r
}

// refusesUnmoved requires the fresh start to refuse as it did over any stage
// file, with every entry of the root exactly where and as it was.
func (s *killedStore) refusesUnmoved(t *testing.T) {
	t.Helper()
	before := settledNativeSnapshot(t, s.root.Path)
	r, err := s.freshStart(t)
	if err == nil || !strings.HasPrefix(err.Error(), "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_") {
		t.Fatalf("the fresh start did not refuse: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, s.root.Path, before)
}

// unrepeated requires the operation to be observed only: it is never admitted
// again, so nothing executes it a second time.
func (s *killedStore) unrepeated(t *testing.T, r *Repo) {
	t.Helper()
	admission, err := r.AdmitMutation(context.Background(), s.prepared)
	if err != nil || admission.Status != "existing" || admission.Record.Phase() != mutation.Prepared {
		t.Fatalf("the operation was admitted again: %+v %v", admission, err)
	}
}

func entries(t *testing.T, directory string) []string {
	t.Helper()
	found, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(found))
	for _, entry := range found {
		names = append(names, entry.Name())
	}
	return names
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	var found unix.Stat_t
	if err := unix.Lstat(path, &found); err != nil || found.Nlink != 1 || uint32(found.Mode)&07777 != 0600 {
		t.Fatalf("%s: %v, links %d, mode %o", filepath.Base(path), err, found.Nlink, found.Mode)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s holds %q %v", filepath.Base(path), got, err)
	}
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s is still there: %v", filepath.Base(path), err)
	}
}

// A kill inside a replacement leaves the unpublished bytes beside the record.
// Whatever they claim, the record stays the only truth.
func TestFreshStartMovesAnUnpublishedStageAside(t *testing.T) {
	s := killed(t)
	s.publish(t)
	receipt := mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "file.md",
		Bytes:        12,
		AfterSHA256:  strings.Repeat("b", 64),
	}
	completed, err := mutation.Rehydrate(s.prepared.Binding(), mutation.Completed, &receipt, nil)
	if err != nil {
		t.Fatal(err)
	}
	unpublished, err := document.Encode(completed)
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.journal(s.stage()), unpublished, 0600)
	// The previous release inspects the Computer root and the profile by their
	// exact names, so neither may gain one.
	root, profile := entries(t, s.root.Path), entries(t, filepath.Dir(s.root.Path))
	r := s.starts(t)
	if now := entries(t, s.root.Path); !slices.Equal(now, root) {
		t.Fatalf("the Computer root held %v, holds %v", root, now)
	}
	if now := entries(t, filepath.Dir(s.root.Path)); !slices.Equal(now, profile) {
		t.Fatalf("the profile held %v, holds %v", profile, now)
	}
	gone(t, s.journal(s.stage()))
	holds(t, s.aside(s.stage()), string(unpublished))
	holds(t, s.journal(s.key), string(s.raw))
	info, err := os.Lstat(s.directory())
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("the directory of the stage files is not private", err)
	}
	s.unrepeated(t, r)
}

// A kill between the link and the removal of a first publication leaves one
// file under two names. Only the stage name goes: moving it would keep the
// record's second link, and the record would never be readable again.
func TestFreshStartDropsTheSecondNameOfAPublishedRecord(t *testing.T) {
	s := killed(t)
	s.publish(t)
	if err := os.Link(s.journal(s.key), s.journal(s.stage())); err != nil {
		t.Fatal(err)
	}
	r := s.starts(t)
	gone(t, s.journal(s.stage()))
	holds(t, s.journal(s.key), string(s.raw))
	s.unrepeated(t, r)
	// Nothing moved, so no directory was made for it.
	gone(t, s.directory())
}

// A kill before the first publication leaves no record at all. The half-written
// bytes are kept, never published; the operation never ran.
func TestFreshStartMovesAStageOfNoRecordAside(t *testing.T) {
	for name, content := range map[string]string{
		"empty": "",
		"half":  `{"schemaVersion":3,`,
	} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			write(t, s.journal(s.stage()), []byte(content), 0600)
			r := s.starts(t)
			holds(t, s.aside(s.stage()), content)
			gone(t, s.journal(s.key))
			if record, err := r.LoadMutation(context.Background(), s.prepared.Binding().Identity); err != nil || record != nil {
				t.Fatal("an unpublished operation has a record", record, err)
			}
		})
	}
}

func TestTwoFreshStartsInARowKeepTheStageAside(t *testing.T) {
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("first"), 0600)
	if err := s.starts(t).Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.starts(t).Close(); err != nil {
		t.Fatal(err)
	}
	holds(t, s.aside(s.stage()), "first")
	// A later kill adds to what an earlier one left.
	second := "." + s.key + ".tmp-8899aabbccddeeff"
	write(t, s.journal(second), []byte("second"), 0600)
	r := s.starts(t)
	holds(t, s.aside(s.stage()), "first")
	holds(t, s.aside(second), "second")
	s.unrepeated(t, r)
}

// Anything else in the journal refuses the fresh start as before, and the
// stage that could have been moved stays where it is too.
func TestFreshStartMovesNothingBesideAnUnexpectedEntry(t *testing.T) {
	other := "." + strings.Repeat("c", 64) + ".json" + leftoverSuffix
	cases := map[string]func(t *testing.T, s *killedStore){
		"foreign name": func(t *testing.T, s *killedStore) { write(t, s.journal("notes.txt"), []byte("x"), 0600) },
		"short suffix": func(t *testing.T, s *killedStore) { write(t, s.journal(other[:len(other)-1]), []byte("x"), 0600) },
		"upper suffix": func(t *testing.T, s *killedStore) {
			write(t, s.journal(strings.TrimSuffix(other, leftoverSuffix)+".tmp-00112233445566AA"), []byte("x"), 0600)
		},
		"symlink": func(t *testing.T, s *killedStore) {
			if err := os.Symlink(s.journal(s.key), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"wrong mode": func(t *testing.T, s *killedStore) {
			write(t, s.journal(other), []byte("x"), 0600)
			if err := os.Chmod(s.journal(other), 0640); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.journal(other), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"pipe": func(t *testing.T, s *killedStore) {
			if err := unix.Mkfifo(s.journal(other), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"too large": func(t *testing.T, s *killedStore) {
			write(t, s.journal(other), make([]byte, document.MaxRecordBytes+1), 0600)
		},
		"a second name outside the journal": func(t *testing.T, s *killedStore) {
			write(t, filepath.Join(s.root.Path, "elsewhere"), []byte("x"), 0600)
			if err := os.Link(filepath.Join(s.root.Path, "elsewhere"), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"a second name on another key's record": func(t *testing.T, s *killedStore) {
			if err := os.Link(s.journal(s.key), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"three names": func(t *testing.T, s *killedStore) {
			for _, name := range []string{"." + s.key + ".tmp-aaaaaaaaaaaaaaaa", "." + s.key + ".tmp-bbbbbbbbbbbbbbbb"} {
				if err := os.Link(s.journal(s.key), s.journal(name)); err != nil {
					t.Fatal(err)
				}
			}
		},
		"a record that is not private": func(t *testing.T, s *killedStore) {
			if err := os.Chmod(s.journal(s.key), 0640); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			spoil(t, s)
			s.refusesUnmoved(t)
		})
	}
}

// The move is refused: the start refuses as before and nothing changed place.
func TestFreshStartRefusesWhenTheStageCannotBeMoved(t *testing.T) {
	cases := map[string]func(t *testing.T, s *killedStore){
		"a file in the directory's place": func(t *testing.T, s *killedStore) {
			write(t, s.directory(), []byte("x"), 0600)
		},
		"a directory others can read": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.directory(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(s.directory(), 0755); err != nil {
				t.Fatal(err)
			}
		},
		"a link to another directory": func(t *testing.T, s *killedStore) {
			if err := os.Symlink(t.TempDir(), s.directory()); err != nil {
				t.Fatal(err)
			}
		},
		"a state directory others can read": func(t *testing.T, s *killedStore) {
			if err := os.Chmod(s.state(), 0755); err != nil {
				t.Fatal(err)
			}
		},
		"the name is taken": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.directory(), 0700); err != nil {
				t.Fatal(err)
			}
			write(t, s.aside(s.stage()), []byte("earlier"), 0600)
		},
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			block(t, s)
			s.refusesUnmoved(t)
		})
	}
}

// Only the installed layout has a state directory to move into. A Computer root
// anywhere else refuses as before and nothing is written beside or above it.
func TestFreshStartMovesNothingOutsideTheInstalledLayout(t *testing.T) {
	for name, path := range map[string][]string{
		"another root":    {"state", "go-core", "other"},
		"another profile": {"state", "other", "computer"},
	} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.root = installedStore(t, path...)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			s.refusesUnmoved(t)
			gone(t, s.directory())
		})
	}
}

// Only a fresh start moves anything.
func TestOtherReadersLeaveTheStageAndRefuse(t *testing.T) {
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("x"), 0600)
	r, err := New(context.Background(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	before := settledNativeSnapshot(t, s.root.Path)
	if unknown, err := r.FreshHistory(context.Background(), false, s.selection); unknown || err != nil {
		t.Fatal(unknown, err)
	}
	_, err = r.InspectFreshProcesses(context.Background(), s.selection)
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_SETTLED")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, s.root.Path, before)
}

// Another process holding the writer lock keeps this one from opening the
// store, so it can move nothing.
func TestAHeldWriterLockKeepsTheStageInPlace(t *testing.T) {
	if path := os.Getenv("FAROL_TEST_HOLD_WRITER_LOCK"); path != "" {
		holdWriterLock(path)
		return
	}
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("x"), 0600)
	holder := exec.Command(os.Args[0], "-test.run=^TestAHeldWriterLockKeepsTheStageInPlace$")
	holder.Env = []string{"FAROL_TEST_HOLD_WRITER_LOCK=" + filepath.Join(s.root.Path, writerName)}
	release, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	said, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = release.Close()
		if err := holder.Wait(); err != nil {
			t.Error(err)
		}
	}()
	if line, err := bufio.NewReader(said).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("the other process does not hold the lock: %q %v", line, err)
	}
	before := settledNativeSnapshot(t, s.root.Path)
	_, err = New(context.Background(), s.root)
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	settledNativePreserved(t, s.root.Path, before)
}

// holdWriterLock is the other process: it holds the lock until its input ends.
func holdWriterLock(path string) {
	lock, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil || unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		os.Exit(1)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = lock.Close()
}

// A kill while a command's output is saved leaves the reservation, the chunks
// that were published and at most one stage file: of a chunk or of the terminal
// result that would name them. The next start runs, the command stays unknown
// and what was saved of its output is never a result.
func TestFreshStartRunsOverAKilledOutputPublication(t *testing.T) {
	for _, kill := range []string{"before the terminal replaced the reservation", "inside a chunk publication"} {
		for _, writes := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, write %t", kill, writes), func(t *testing.T) {
				value := terminalValue([]byte("saved output"), []byte("saved error"))
				value.Intent.Seal.Write = writes
				id := document.ProcessIdentity(value.Scope, value.Intent.OperationID)
				key, err := document.RecordKey(id)
				if err != nil {
					t.Fatal(err)
				}
				reserved, err := document.EncodeProcess(value.Scope, value.Intent)
				if err != nil {
					t.Fatal(err)
				}
				terminal, chunks, err := document.EncodeProcessTerminal(value)
				if err != nil || len(chunks) != 2 {
					t.Fatal(len(chunks), err)
				}
				root := installedStore(t, "state", "go-core", "computer")
				s := &killedStore{
					root: root,
					selection: SettledSelection{
						OwnerID:    id.OwnerID,
						ProfileID:  id.ProfileID,
						ComputerID: id.ComputerID,
					},
					key: key,
				}
				publish := func(name string, raw []byte) { write(t, s.journal(name), raw, 0600) }
				publish(key, reserved)
				publish(chunks[0].Key, chunks[0].Raw)
				stage, staged := "."+key+leftoverSuffix, terminal
				if kill == "inside a chunk publication" {
					stage, staged = "."+chunks[1].Key+leftoverSuffix, chunks[1].Raw[:len(chunks[1].Raw)/2]
				} else {
					publish(chunks[1].Key, chunks[1].Raw)
				}
				publish(stage, staged)

				r := s.starts(t)
				gone(t, s.journal(stage))
				holds(t, s.aside(stage), string(staged))
				holds(t, s.journal(key), string(reserved))
				holds(t, s.journal(chunks[0].Key), string(chunks[0].Raw))
				if unknown, err := r.InspectFreshProcesses(context.Background(), s.selection); err != nil || unknown != writes {
					t.Fatalf("the earlier command reads %t %v", unknown, err)
				}
				if result, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
					Identity: id,
					Client:   identity.ChatGPT,
				}); err != nil || result != nil {
					t.Fatalf("an unsaved result was read: %v %v", result, err)
				}
			})
		}
	}
}

// earlier makes the directory that builds no release carried kept the set-aside
// stage files in, with one file of each name.
func (s *killedStore) earlier(t *testing.T, mode os.FileMode, names ...string) string {
	t.Helper()
	directory := filepath.Join(s.root.Path, earlierAside)
	if err := os.Mkdir(directory, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, mode); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		write(t, filepath.Join(directory, name), []byte("kept "+name), 0600)
	}
	return directory
}

func TestFreshStartMovesTheEarlierDirectoryOfStageFiles(t *testing.T) {
	s := killed(t)
	s.publish(t)
	names := []string{s.stage(), "." + s.key + ".tmp-8899aabbccddeeff"}
	old := s.earlier(t, 0700, names...)
	s.unrepeated(t, s.starts(t))
	gone(t, old)
	for _, name := range names {
		holds(t, s.aside(name), "kept "+name)
	}
}

func TestFreshStartRemovesAnEmptyEarlierDirectory(t *testing.T) {
	s := killed(t)
	old := s.earlier(t, 0700)
	s.starts(t)
	gone(t, old)
	gone(t, s.directory())
}

// What is not the set-aside files alone stays where it is, for the inspections
// to refuse as they did.
func TestFreshStartLeavesAnEarlierDirectoryItCannotProve(t *testing.T) {
	for name, arrange := range map[string]func(*testing.T, *killedStore) string{
		"foreign name": func(t *testing.T, s *killedStore) string {
			return s.earlier(t, 0700, s.stage(), "notes")
		},
		"open directory": func(t *testing.T, s *killedStore) string {
			return s.earlier(t, 0755, s.stage())
		},
		"open file": func(t *testing.T, s *killedStore) string {
			old := s.earlier(t, 0700, s.stage())
			if err := os.Chmod(filepath.Join(old, s.stage()), 0644); err != nil {
				t.Fatal(err)
			}
			return old
		},
		"second name": func(t *testing.T, s *killedStore) string {
			old := s.earlier(t, 0700, s.stage())
			if err := os.Link(filepath.Join(old, s.stage()), filepath.Join(s.state(), "other")); err != nil {
				t.Fatal(err)
			}
			return old
		},
		"link": func(t *testing.T, s *killedStore) string {
			target := filepath.Join(s.state(), "other")
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(target, s.stage()), []byte("kept"), 0600)
			old := filepath.Join(s.root.Path, earlierAside)
			if err := os.Symlink(target, old); err != nil {
				t.Fatal(err)
			}
			return old
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			old := arrange(t, s)
			before := entries(t, old)
			s.starts(t)
			if after := entries(t, old); !slices.Equal(before, after) {
				t.Fatalf("the earlier directory changed: %v, then %v", before, after)
			}
			gone(t, s.directory())
		})
	}
}

// retiredKind names the kind of each retired version.
var retiredKind = map[string]string{
	"7":  "workspace_owner_selftest_scratch",
	"8":  "workspace_owner_selftest_cleanup",
	"9":  "workspace_owner_selftest_file_cleanup",
	"10": "workspace_owner_selftest_run",
	"11": "workspace_owner_selftest_marker",
}

// retiredRecords are the five kinds as the removed self-test wrote them, taken
// from its encoders before they went, with the file edit one of its runs made.
func retiredRecords(t *testing.T) []settledBytes {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("internal", "document", "testdata", "retired.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []settledBytes
	for _, line := range bytes.SplitAfter(golden, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		key, raw, found := bytes.Cut(line, []byte(" "))
		if !found {
			t.Fatal("golden line")
		}
		out = append(out, settledBytes{
			key: string(key),
			raw: raw,
		})
	}
	return out
}

func retiredSelection() SettledSelection {
	return SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
}

func recordsOfVersion(t *testing.T, records []settledBytes, version string) []settledBytes {
	t.Helper()
	var out []settledBytes
	for _, record := range records {
		if bytes.HasPrefix(record.raw, []byte(`{"schemaVersion":`+version+`,`)) {
			out = append(out, record)
		}
	}
	if len(out) == 0 {
		t.Fatal("no golden record of version", version)
	}
	return out
}

func ownerEdit(t *testing.T, operation string) *mutation.State {
	t.Helper()
	state, err := mutation.NewPrepared(mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: operation,
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("c", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func storedBytes(t *testing.T, root Root, records []settledBytes) {
	t.Helper()
	for _, record := range records {
		got, err := os.ReadFile(filepath.Join(root.Path, "mutations", record.key))
		if err != nil || !bytes.Equal(got, record.raw) {
			t.Fatal("retained record changed", record.key, err)
		}
	}
}

func TestRetiredRecordsStartReopenAndAdmit(t *testing.T) {
	_, ordinary := settledHistoryFixture(t, 30)
	records := append(retiredRecords(t), ordinary...)
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		recordsOfVersion(t, records, version)
	}
	root := settledNativeFixtureForRecords(t, records)
	for n, operation := range []string{"after-first-start", "after-reopen"} {
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		unknown, err := r.FreshHistory(context.Background(), true, retiredSelection())
		if err != nil || unknown {
			t.Fatal(n, "retired records changed the start", unknown, err)
		}
		if writes := r.UnsettledWrites(); len(writes) != 0 {
			t.Fatal(n, "a retired record was listed as an unsettled write", writes)
		}
		admitted, err := r.AdmitMutation(context.Background(), ownerEdit(t, operation))
		if err != nil || admitted.Status != repoport.MutationAdmitted {
			t.Fatal(n, "new mutation", admitted.Status, err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		storedBytes(t, root, records)
	}
}

func TestRetiredRecordsDamagedOrUnknownStillRefuseTheStart(t *testing.T) {
	const refused = "COMPUTER_MUTATION_STORE_NOT_PRESERVED"
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		record := recordsOfVersion(t, retiredRecords(t), version)[0]
		foreign := retiredSelection()
		foreign.OwnerID = "other"
		_, err := qualifyFreshProcessHistory([]settledBytes{record}, foreign)
		code(t, err, refused)
		header := []byte(`{"schemaVersion":` + version + `,`)
		for name, damaged := range map[string]settledBytes{
			"truncated":       {record.key, record.raw[:len(record.raw)-2]},
			"trailing":        {record.key, append(slices.Clone(record.raw), ' ')},
			"spaced":          {record.key, bytes.Replace(record.raw, []byte(`"record":{`), []byte(`"record": {`), 1)},
			"another field":   {record.key, bytes.Replace(record.raw, []byte(`,"record":`), []byte(`,"extra":1,"record":`), 1)},
			"another key":     {strings.Repeat("a", 64) + ".json", record.raw},
			"another owner":   {record.key, bytes.ReplaceAll(record.raw, []byte(`"ownerId":"owner"`), []byte(`"ownerId":"other"`))},
			"no identity":     {record.key, []byte(string(header) + `"kind":"` + retiredKind[version] + `","record":{}}` + "\n")},
			"another version": {record.key, bytes.Replace(record.raw, header, []byte(`{"schemaVersion":99,`), 1)},
			"another kind":    {record.key, bytes.Replace(record.raw, []byte(`workspace_owner_selftest_`), []byte(`workspace_owner_unknown_`), 1)},
		} {
			root := settledNativeFixtureForRecords(t, []settledBytes{damaged})
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.InspectFreshProcesses(context.Background(), retiredSelection())
			if err == nil || err.Error() != refused {
				t.Fatal(version, name, err)
			}
			if _, err := r.FreshHistory(context.Background(), true, retiredSelection()); err == nil {
				t.Fatal(version, name, "a damaged record started")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			storedBytes(t, root, []settledBytes{damaged})
		}
	}
}

// A scratch record lies under the key of an ordinary owner edit. Its operation
// ID stays used: admission answers with a record of another binding, which the
// service refuses as an operation conflict, and nothing rewrites the record.
func TestRetiredScratchOperationStaysUsed(t *testing.T) {
	records := recordsOfVersion(t, retiredRecords(t), "7")
	r, root := freshStoreOver(t, retiredSelection(), records)
	for _, operation := range []string{"00000000-0000-4000-8000-000000000099", "00000000-0000-4000-8000-0000000000aa", "00000000-0000-4000-8000-0000000000cc"} {
		edit := ownerEdit(t, operation)
		admitted, err := r.AdmitMutation(context.Background(), edit)
		if err != nil || admitted.Status != repoport.MutationExisting || admitted.Record == nil {
			t.Fatal(operation, admitted.Status, err)
		}
		held := admitted.Record.Binding()
		if held.Identity != edit.Binding().Identity || held == edit.Binding() {
			t.Fatal(operation, "held binding", held)
		}
		loaded, err := r.LoadMutation(context.Background(), held.Identity)
		if err != nil || loaded == nil || loaded.Binding() != held {
			t.Fatal(operation, "load", err)
		}
		refused, err := loaded.Refuse(mutation.Failure{
			Code:   "WORKSPACE_MUTATION_CONFLICT",
			Source: "native-workspace",
		})
		if err != nil {
			t.Fatal(err)
		}
		code(t, r.SaveMutation(context.Background(), refused), "WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	storedBytes(t, root, records)
}

// The other four kinds have their own keys and never held an operation ID
// against an ordinary edit.
func TestRetiredRunAndMarkerHoldNoEditKey(t *testing.T) {
	var records []settledBytes
	for _, version := range []string{"8", "9", "10", "11"} {
		records = append(records, recordsOfVersion(t, retiredRecords(t), version)...)
	}
	r, root := freshStoreOver(t, retiredSelection(), records)
	for _, operation := range []string{"00000000-0000-4000-8000-000000000099", "00000000-0000-4000-8000-0000000000aa", "00000000-0000-4000-8000-0000000000cc"} {
		admitted, err := r.AdmitMutation(context.Background(), ownerEdit(t, operation))
		if err != nil || admitted.Status != repoport.MutationAdmitted {
			t.Fatal(operation, admitted.Status, err)
		}
	}
	storedBytes(t, root, records)
}
