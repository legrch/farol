//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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
			entries[n] = settledBytes{key: entry.key, raw: bytes.Clone(entry.raw)}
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
	// A cleanup of one scratch file asks for the write it undoes, which the
	// qualifier does not keep.
	for _, part := range []string{"", "file", "creation"} {
		name := "valid-file-cleanup"
		if part != "" {
			name = "file-cleanup-without-" + part
		}
		corpora = append(corpora, historyCorpus{name, selection, append(clone(), fileCleanupHistory(t, part)...)})
	}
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
	entries = append(entries, settledBytes{key: strings.Repeat("a", 64) + ".json", raw: []byte(`{"schemaVersion":9,"kind":"unknown","record":{}}`)})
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

func inspectOriginal(r *Repository, selection SettledSelection) (bool, error) {
	ctx := context.Background()
	return r.inspectProcessHistory(ctx, selection, 4096, freshInventoryBytes, func(entries []settledBytes, selection SettledSelection) (bool, error) {
		return legacyQualifyFreshProcessHistory(ctx, entries, selection, len(entries))
	})
}

// On a real store under the old walls the streaming inspection and the original
// hold-everything inspection agree on the verdict, for the qualifier corpora and
// for the faults that only a real directory has.
func TestFreshInspectionMatchesHoldEverythingOriginalUnderOldWalls(t *testing.T) {
	type damage struct {
		name  string
		apply func(t *testing.T, mutations string, entries []settledBytes)
	}
	damages := []damage{
		{"stage-file", func(t *testing.T, mutations string, _ []settledBytes) {
			write(t, filepath.Join(mutations, "."+strings.Repeat("a", 64)+".json.tmp-1"), []byte("x"), 0600)
		}},
		{"group-readable-record", func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Chmod(filepath.Join(mutations, entries[0].key), 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty-record", func(t *testing.T, mutations string, entries []settledBytes) {
			write(t, filepath.Join(mutations, entries[0].key), nil, 0600)
		}},
		{"symlink-record", func(t *testing.T, mutations string, entries []settledBytes) {
			path := filepath.Join(mutations, entries[0].key)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(entries[1].key, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory-record", func(t *testing.T, mutations string, entries []settledBytes) {
			path := filepath.Join(mutations, entries[0].key)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard-linked-record", func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Link(filepath.Join(mutations, entries[0].key), filepath.Join(mutations, "..", "second-link")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, corpus := range historyCorpora(t) {
		t.Run(corpus.name, func(t *testing.T) {
			compareStores(t, corpus.selection, corpus.entries, nil)
		})
	}
	selection, base := settledHistoryFixture(t, 60)
	for _, d := range damages {
		t.Run(d.name, func(t *testing.T) {
			compareStores(t, selection, base, d.apply)
		})
	}
}

func write(t *testing.T, path string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
}

func compareStores(t *testing.T, selection SettledSelection, entries []settledBytes, apply func(*testing.T, string, []settledBytes)) {
	t.Helper()
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	if apply != nil {
		apply(t, filepath.Join(root.Path, "mutations"), entries)
	}
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before := settledNativeSnapshot(t, root.Path)
	want := verdict(inspectOriginal(r, selection))
	got := verdict(r.InspectFreshProcesses(context.Background(), selection))
	if got != want {
		t.Fatalf("streaming gave %q, the original gave %q", got, want)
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

// With more than one fault in a store the hold-everything inspection refused in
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
				root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, base)
				c.run(t, filepath.Join(root.Path, "mutations"), firstFault)
				r, err := New(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				_, oldErr := inspectOriginal(r, selection)
				_, newErr := r.InspectFreshProcesses(context.Background(), selection)
				code(t, oldErr, c.want)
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
	invalid := SettledSelection{ProfileID: "profile", ComputerID: "computer"}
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
			root, _, _, _ := settledNativeFixtureForRecords(t, invalid, nil, c.entries)
			if c.stage {
				write(t, filepath.Join(root.Path, "mutations", "."+strings.Repeat("a", 64)+".json.tmp-1"), []byte("x"), 0600)
			}
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			_, oldErr := inspectOriginal(r, invalid)
			_, newErr := r.InspectFreshProcesses(context.Background(), invalid)
			code(t, oldErr, c.want)
			code(t, newErr, c.want)
		})
	}
}

// fileCleanupHistory is a scratch folder, the file written into it and the
// cleanup of that file, without the one named.
func fileCleanupHistory(t *testing.T, without string) []settledBytes {
	t.Helper()
	creation, file, inventory := fileCleanupFixture(t)
	cleanup, err := domain.RestoreScratchFileCleanup(*inventory, domain.Completed, nil)
	if err != nil {
		t.Fatal(err)
	}
	creationKey, creationErr := recordKey(creation.Binding().Identity)
	fileKey, fileErr := recordKey(file.Binding().Identity)
	cleanupKey, cleanupErr := scratchCleanupKey(creation.Binding().Identity)
	creationRaw, a := encode(creation)
	fileRaw, b := encode(file)
	cleanupRaw, c := encodeScratchFileCleanup(cleanup)
	if err := errors.Join(creationErr, fileErr, cleanupErr, a, b, c); err != nil {
		t.Fatal(err)
	}
	out := []settledBytes{{key: cleanupKey, raw: cleanupRaw}}
	if without != "file" {
		out = append(out, settledBytes{key: fileKey, raw: fileRaw})
	}
	if without != "creation" {
		out = append(out, settledBytes{key: creationKey, raw: creationRaw})
	}
	return out
}

// A fresh start opens every record once. Only the write a file cleanup asks for
// is read a second time.
func TestFreshHistoryReadsEachRecordOnce(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 900)
	added := fileCleanupHistory(t, "")
	entries = append(entries, added...)
	r, _ := freshStoreOver(t, selection, entries)
	// Records that changed just before the start are read again.
	time.Sleep(2 * stampMargin)
	var mu sync.Mutex
	opened := map[string]int{}
	r.disk.(*disk).opened = func(key string) {
		mu.Lock()
		defer mu.Unlock()
		opened[key]++
	}
	if unknown, err := r.FreshHistory(context.Background(), true, selection); err != nil || unknown {
		t.Fatalf("unknown=%v err=%v", unknown, err)
	}
	asked := added[1].key
	for _, entry := range entries {
		want := 1
		if entry.key == asked {
			want = 2
		}
		if opened[entry.key] != want {
			t.Fatalf("record %s was opened %d times, want %d", entry.key, opened[entry.key], want)
		}
	}
	if len(opened) != len(entries) {
		t.Fatalf("%d records opened of %d", len(opened), len(entries))
	}
}

// Settled history leaves the qualifier nothing to hold but its keys: what stays
// is what a later check asks for, the unfinished processes here.
func TestHistoryQualifierKeepsOnlyWhatALaterCheckAsksFor(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 90)
	q, err := newHistoryQualifier(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := q.add(entry.key, entry.raw); err != nil {
			t.Fatal(err)
		}
	}
	held := len(q.claims) + len(q.chunks) + len(q.scratchParents) + len(q.cleanupChildren) + len(q.fileCleanupChildren) + len(q.selfTestParents) + len(q.selfTestMarkers)
	if held != 0 || len(q.reservations) != 30 || len(q.seen) != len(entries) {
		t.Fatalf("held=%d reservations=%d seen=%d of %d", held, len(q.reservations), len(q.seen), len(entries))
	}
}
