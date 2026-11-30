//go:build darwin

package mutation

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
)

// Disposable native storage only. Reservations model retained history, not
// real processes or proof that an uncertain effect has settled.
func freshHistoryBoundaryFixture(t *testing.T, count int) (SettledSelection, []settledBytes) {
	t.Helper()
	_, _, scope, intent := processFixture()
	selection := SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	entries := make([]settledBytes, 0, count)
	for n := 0; n < count; n++ {
		intent.OperationID = fmt.Sprintf("retained-boundary-%d", n)
		intent.Seal.Write = n == 0
		raw, err := encodeProcess(scope, intent)
		if err != nil {
			t.Fatal(err)
		}
		key, err := recordKey(processIdentity(scope, intent.OperationID))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, settledBytes{key: key, raw: raw})
	}
	return selection, entries
}

func TestFreshHistoryOverOldLimitAllowsNewIndependentReservation(t *testing.T) {
	_, _, scope, intent := processFixture()
	selection := SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	entries := make([]settledBytes, 0, 129)
	for n := 0; n < 129; n++ {
		intent.OperationID = fmt.Sprintf("retained-read-%d", n)
		intent.Seal.Write = false
		raw, err := encodeProcess(scope, intent)
		if err != nil {
			t.Fatal(err)
		}
		key, err := recordKey(processIdentity(scope, intent.OperationID))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, settledBytes{key: key, raw: raw})
	}
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || unknown {
		t.Fatalf("read-only history: unknown=%v err=%v", unknown, err)
	}
	if eligible, err := r.InspectStagingProcesses(context.Background(), selection); err == nil || eligible {
		t.Fatalf("staging must retain its original bounded policy: eligible=%v err=%v", eligible, err)
	}
	reservation, err := r.ConnectorProcessReservation(scope)
	if err != nil {
		t.Fatal(err)
	}
	intent.OperationID = "independent-new-read"
	out, err := reservation.Reserve(context.Background(), intent)
	if err != nil || out == nil || out.Status != processsvc.Reserved {
		t.Fatalf("fresh reservation: %+v %v", out, err)
	}
	unknown, err = r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || unknown {
		t.Fatalf("history after new reservation: unknown=%v err=%v", unknown, err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root.Path, "mutations", entry.key))
		if err != nil || !bytes.Equal(raw, entry.raw) {
			t.Fatal("retained record changed", err)
		}
	}
}

func TestFreshHistoryOverOldLimitPreservesUnknownAndReopens(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 129)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	before := settledNativeSnapshot(t, root.Path)
	for n := 0; n < 2; n++ {
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		unknown, inspectErr := r.InspectFreshProcesses(context.Background(), selection)
		closeErr := r.Close()
		if inspectErr != nil || closeErr != nil || !unknown {
			t.Fatalf("reopen %d: unknown=%v inspect=%v close=%v", n, unknown, inspectErr, closeErr)
		}
		settledNativePreserved(t, root.Path, before)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root.Path, "mutations", entry.key))
		if err != nil || !bytes.Equal(raw, entry.raw) {
			t.Fatal("retained record changed", err)
		}
	}
}

func TestFreshHistoryPastOldBoundsPreservesRecords(t *testing.T) {
	for _, count := range []int{127, 128, 129, 257, 512, 513} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			selection, entries := freshHistoryBoundaryFixture(t, count)
			root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
			before := settledNativeSnapshot(t, root.Path)
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			unknown, inspectErr := r.InspectFreshProcesses(context.Background(), selection)
			if closeErr := r.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if inspectErr != nil || !unknown {
				t.Fatalf("history: unknown=%v err=%v", unknown, inspectErr)
			}
			settledNativePreserved(t, root.Path, before)
		})
	}
}

func TestFreshHistoryLatePageReplacementRefuses(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 257)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	d, err := openNativeMode(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	o := &nativeSettledObservation{d: d, recordCount: len(entries), ctx: context.Background(), maxBytes: freshInventoryBytes}
	defer func() {
		for _, file := range o.files {
			_ = file.file.Close()
		}
	}()
	observed, err := o.inventory()
	if err != nil {
		t.Fatal(err)
	}
	last := observed[len(observed)-1]
	path := filepath.Join(root.Path, "mutations", last.key)
	replacement := filepath.Join(root.Path, "replacement")
	if err := os.WriteFile(replacement, last.raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	afterChange := settledNativeSnapshot(t, root.Path)
	if err := o.recheck(observed); err == nil {
		t.Fatal("same-byte late-page replacement was accepted")
	}
	settledNativePreserved(t, root.Path, afterChange)
}

func TestFreshHistoryCrossPageParentAndOutput(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 1024)
	result := terminalValue(bytes.Repeat([]byte("a"), processOutputChunkBytes+1), []byte("error"))
	result.Intent.OperationID = "cross-page-terminal"
	raw, chunks, err := encodeProcessTerminal(result)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := recordKey(processIdentity(result.Scope, result.Intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	entries = append(entries, settledBytes{key: parent, raw: raw})
	for _, chunk := range chunks {
		entries = append(entries, settledBytes{key: chunk.key, raw: chunk.raw})
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.key)
	}
	sort.Strings(keys)
	first, last := sort.SearchStrings(keys, parent), sort.SearchStrings(keys, parent)
	for _, chunk := range chunks {
		position := sort.SearchStrings(keys, chunk.key)
		if position < first {
			first = position
		}
		if position > last {
			last = position
		}
	}
	if last-first < 256 {
		t.Fatal("fixture did not span a full inventory page")
	}
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	before := settledNativeSnapshot(t, root.Path)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || !unknown {
		t.Fatalf("cross-page history: unknown=%v err=%v", unknown, err)
	}
	settledNativePreserved(t, root.Path, before)
	chunkPath := filepath.Join(root.Path, "mutations", chunks[0].key)
	if err := os.WriteFile(chunkPath, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	changed := settledNativeSnapshot(t, root.Path)
	if _, err := r.InspectFreshProcesses(context.Background(), selection); err == nil {
		t.Fatal("corrupt chunk was accepted")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, root.Path, changed)
}

func TestFreshInventoryByteBudgetPreservesRecords(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 1)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	before := settledNativeSnapshot(t, root.Path)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.inspectProcessHistory(context.Background(), selection, 0, 1, qualifyFreshProcessHistory)
	if closeErr := r.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err == nil {
		t.Fatal("inventory exceeding its byte budget was accepted")
	}
	settledNativePreserved(t, root.Path, before)
}

func TestFreshInventoryByteBudgetCumulativeBoundary(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 2)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	before := settledNativeSnapshot(t, root.Path)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	budget := int64(len(entries[0].raw) + len(entries[1].raw))
	if _, err := r.inspectProcessHistory(context.Background(), selection, 0, budget-1, qualifyFreshProcessHistory); err == nil {
		t.Fatal("under-budget inspection was accepted")
	}
	unknown, err := r.inspectProcessHistory(context.Background(), selection, 0, budget, qualifyFreshProcessHistory)
	if err != nil || !unknown {
		t.Fatalf("exact byte budget: unknown=%v err=%v", unknown, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, root.Path, before)
}

func TestFreshHistoryLateCancellationKeepsUnknown(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 129)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	before := settledNativeSnapshot(t, root.Path)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unknown, inspectErr := r.inspectProcessHistory(ctx, selection, 0, freshInventoryBytes, func(entries []settledBytes, selection SettledSelection) (bool, error) {
		unknown, err := qualifyFreshProcessHistory(entries, selection)
		if err != nil || !unknown {
			t.Fatalf("fixture did not qualify original unknown: unknown=%v err=%v", unknown, err)
		}
		cancel()
		return unknown, nil
	})
	if closeErr := r.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if inspectErr == nil || !unknown {
		t.Fatalf("late cancellation lost UNKNOWN: unknown=%v err=%v", unknown, inspectErr)
	}
	settledNativePreserved(t, root.Path, before)
}

func TestFreshHistoryCancellationDuringCloseReleasesFilesAndKeepsLock(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixture(t, 2)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	files := make([]settledFile, 0, len(entries))
	for _, entry := range entries {
		file, err := os.Open(filepath.Join(root.Path, "mutations", entry.key))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, settledFile{file: file})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closed := 0
	err = closeFreshFiles(ctx, files, func(file *os.File) error {
		closed++
		if closed == 1 {
			cancel()
		}
		return file.Close()
	})
	if err == nil || closed != len(files) {
		t.Fatalf("cancelled close: closed=%d err=%v", closed, err)
	}
	for _, file := range files {
		if _, err := file.file.Stat(); err == nil {
			t.Fatal("file remained open")
		}
	}
	if other, err := New(context.Background(), root); err == nil {
		if other != nil {
			_ = other.Close()
		}
		t.Fatal("writer lock was released during record close")
	}
}

// oldFileWall is the count at which fresh inspection used to refuse a store.
// The wall is gone; the tests keep its value to prove they run past it.
const oldFileWall = 4096

// settledHistoryFixture returns settled history of the three common shapes in
// equal parts: read-only reservations, terminals with two output chunks, and
// completed file mutations. Every key is distinct and nothing is unsettled.
func settledHistoryFixture(t *testing.T, records int) (SettledSelection, []settledBytes) {
	t.Helper()
	// Encoding thousands of records dominates the cost, so a size is built once.
	// The entries are shared and read-only; callers receive their own slice.
	settledHistoryMu.Lock()
	defer settledHistoryMu.Unlock()
	cached, ok := settledHistoryCache[records]
	if !ok {
		selection, entries := buildSettledHistory(t, records)
		cached = settledHistoryEntries{selection, entries}
		settledHistoryCache[records] = cached
	}
	return cached.selection, slices.Clone(cached.entries)
}

type settledHistoryEntries struct {
	selection SettledSelection
	entries   []settledBytes
}

var (
	settledHistoryMu    sync.Mutex
	settledHistoryCache = map[int]settledHistoryEntries{}
)

func buildSettledHistory(t *testing.T, records int) (SettledSelection, []settledBytes) {
	t.Helper()
	_, _, scope, intent := processFixture()
	selection := SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	_, _, prepared := connectorV3Fixture(t)
	entries := make([]settledBytes, 0, records+records/3)
	add := func(key string, raw []byte) { entries = append(entries, settledBytes{key: key, raw: raw}) }
	for n := 0; n < records; n++ {
		switch n % 3 {
		case 0:
			intent.OperationID = fmt.Sprintf("settled-reservation-%d", n)
			intent.Seal.Write = false
			raw, err := encodeProcess(scope, intent)
			if err != nil {
				t.Fatal(err)
			}
			key, err := recordKey(processIdentity(scope, intent.OperationID))
			if err != nil {
				t.Fatal(err)
			}
			add(key, raw)
		case 1:
			b := prepared.Binding()
			b.Identity.OperationID = fmt.Sprintf("settled-write-%d", n)
			receipt := domain.Receipt{Operation: domain.WriteKind, RelativePath: b.RelativePath, Bytes: 12, AfterSHA256: strings.Repeat("b", 64)}
			state, err := domain.Restore(b, domain.Completed, &receipt, nil)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encode(state)
			if err != nil {
				t.Fatal(err)
			}
			key, err := recordKey(b.Identity)
			if err != nil {
				t.Fatal(err)
			}
			add(key, raw)
		default:
			result := terminalValue([]byte(fmt.Sprintf("out-%d", n)), []byte("err"))
			result.Intent.OperationID = fmt.Sprintf("settled-terminal-%d", n)
			raw, chunks, err := encodeProcessTerminal(result)
			if err != nil {
				t.Fatal(err)
			}
			key, err := recordKey(processIdentity(result.Scope, result.Intent.OperationID))
			if err != nil {
				t.Fatal(err)
			}
			add(key, raw)
			for _, chunk := range chunks {
				add(chunk.key, chunk.raw)
			}
		}
	}
	return selection, entries
}

// unsettledWriteBeyond returns a write-capable reservation whose key sorts after
// every given key: the last position of a sorted inventory.
func unsettledWriteBeyond(t *testing.T, entries []settledBytes) settledBytes {
	t.Helper()
	_, _, scope, intent := processFixture()
	last := ""
	for _, entry := range entries {
		last = max(last, entry.key)
	}
	for n := 0; n < 1_000_000; n++ {
		intent.OperationID = fmt.Sprintf("unsettled-write-%d", n)
		intent.Seal.Write = true
		key, err := recordKey(processIdentity(scope, intent.OperationID))
		if err != nil {
			t.Fatal(err)
		}
		if key > last {
			raw, err := encodeProcess(scope, intent)
			if err != nil {
				t.Fatal(err)
			}
			return settledBytes{key: key, raw: raw}
		}
	}
	t.Fatal("no key sorts last")
	return settledBytes{}
}

func freshStoreOver(t *testing.T, selection SettledSelection, entries []settledBytes) (*Repository, Root) {
	t.Helper()
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, root
}

// Doc 37 test 1. Over 4,096 files the old inspection refused the whole start.
func TestFreshHistoryPastOldFileWallQualifies(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 5000)
	if len(entries) <= oldFileWall {
		t.Fatalf("fixture has %d files, not past the old wall", len(entries))
	}
	r, root := freshStoreOver(t, selection, entries)
	before := settledNativeSnapshot(t, root.Path)
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || unknown {
		t.Fatalf("settled history past the file wall: unknown=%v err=%v", unknown, err)
	}
	settledNativePreserved(t, root.Path, before)
}

// Doc 37 test 2. The unsettled write is the last key of 5,000 records and still
// yields the one UNKNOWN bit.
func TestFreshHistoryPastOldFileWallKeepsUnsettledWrite(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 5000)
	entries = append(entries, unsettledWriteBeyond(t, entries))
	if len(entries) <= oldFileWall {
		t.Fatalf("fixture has %d files, not past the old wall", len(entries))
	}
	r, root := freshStoreOver(t, selection, entries)
	before := settledNativeSnapshot(t, root.Path)
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || !unknown {
		t.Fatalf("unsettled write past the file wall: unknown=%v err=%v", unknown, err)
	}
	settledNativePreserved(t, root.Path, before)
}

// Doc 37 test 3. A malformed record deep in the store still refuses with the
// preserved-store code, never an unknown bit and never a pass.
func TestFreshHistoryPastOldFileWallRefusesMalformedRecord(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 5000)
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.key)
	}
	sort.Strings(keys)
	r, root := freshStoreOver(t, selection, entries)
	if err := os.WriteFile(filepath.Join(root.Path, "mutations", keys[4500]), []byte(`{"schemaVersion":`), 0600); err != nil {
		t.Fatal(err)
	}
	before := settledNativeSnapshot(t, root.Path)
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if unknown {
		t.Fatal("malformed history reported an unknown bit")
	}
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_PRESERVED")
	settledNativePreserved(t, root.Path, before)
}

// largeOutputTerminals returns settled terminals with full-size output chunks
// until their records total more than over bytes. One real encoding is shared:
// the operation ID and the parent key are replaced inside it. That keeps the
// canonical bytes valid and costs a hash per chunk instead of a re-encode.
func largeOutputTerminals(t *testing.T, over int64) (SettledSelection, []settledBytes, int64) {
	t.Helper()
	random := rand.New(rand.NewSource(1))
	stdout := make([]byte, 1<<20)
	random.Read(stdout)
	template := terminalValue(stdout, nil)
	templateID := fmt.Sprintf("large-output-%06d", 0)
	template.Intent.OperationID = templateID
	templateRaw, templateChunks, err := encodeProcessTerminal(template)
	if err != nil {
		t.Fatal(err)
	}
	templateKey, err := recordKey(processIdentity(template.Scope, templateID))
	if err != nil {
		t.Fatal(err)
	}
	selection := SettledSelection{OwnerID: template.Scope.OwnerID, ProfileID: template.Scope.Host.ProfileID, ComputerID: template.Scope.ComputerID}
	var entries []settledBytes
	var total int64
	for n := 0; total <= over; n++ {
		id := fmt.Sprintf("large-output-%06d", n)
		key, err := recordKey(processIdentity(template.Scope, id))
		if err != nil {
			t.Fatal(err)
		}
		raw := bytes.ReplaceAll(templateRaw, []byte(templateID), []byte(id))
		entries = append(entries, settledBytes{key: key, raw: raw})
		total += int64(len(raw))
		for _, chunk := range templateChunks {
			raw := bytes.ReplaceAll(chunk.raw, []byte(templateKey), []byte(key))
			var envelope processOutputEnvelope
			if err := decodeStrict(raw, &envelope); err != nil {
				t.Fatal(err)
			}
			r := envelope.Record
			digest := processOutputDigest{Offset: r.Offset, Bytes: uint32(len(r.Data)), SHA256: r.SHA256}
			entries = append(entries, settledBytes{key: processOutputKey(key, r.Stream, digest), raw: raw})
			total += int64(len(raw))
		}
	}
	return selection, entries, total
}

// Doc 37 test 4. Output records beyond the old 64 MiB content wall qualify, and
// the inspection holds none of their bytes: the heap grows by a fraction of the
// store, where the old inspection kept every record in memory.
func TestFreshHistoryPastOldByteWallQualifies(t *testing.T) {
	selection, entries, total := largeOutputTerminals(t, freshInventoryBytes+freshInventoryBytes/16)
	r, _ := freshStoreOver(t, selection, entries)
	// No snapshot of the profile is kept here: it would hold the whole store in
	// memory and stretch the collector's headroom past what is being measured.
	entries = nil
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var stats runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				runtime.ReadMemStats(&stats)
				peak = max(peak, stats.HeapAlloc)
			}
		}
	}()
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	close(stop)
	<-done
	if err != nil || unknown {
		t.Fatalf("%d bytes of settled output: unknown=%v err=%v", total, unknown, err)
	}
	if grown := int64(peak) - int64(base.HeapAlloc); grown > total/4 {
		t.Fatalf("heap grew by %d bytes while inspecting %d bytes of records", grown, total)
	}
}
