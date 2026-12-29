//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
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
	d, err := openNativeMode(context.Background(), root, false)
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
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	// The parent and its chunks must lie far apart in the directory's own listing
	// order, so a page-wise reader would see them on different pages.
	listed := listedKeys(t, root)
	position := func(key string) int { return slices.Index(listed, key) }
	first, last := position(parent), position(parent)
	for _, chunk := range chunks {
		first, last = min(first, position(chunk.key)), max(last, position(chunk.key))
	}
	if last-first < 256 {
		t.Skipf("this volume lists the fixture's parent and chunks within %d names of each other", last-first)
	}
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

// unsettledWrite returns a write-capable reservation: the one UNKNOWN bit. The
// verdict does not depend on where it lands in a listing.
func unsettledWrite(t *testing.T) settledBytes {
	t.Helper()
	return unsettledProcess(t, "unsettled-write")
}

func unsettledProcess(t *testing.T, operation string) settledBytes {
	t.Helper()
	_, _, scope, intent := processFixture()
	intent.OperationID = operation
	intent.Seal.Write = true
	key, err := recordKey(processIdentity(scope, intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	return settledBytes{key: key, raw: raw}
}

// listedKeys returns the names of a store in the order the directory lists
// them, which is not sorted and differs between volumes.
func listedKeys(t *testing.T, root Root) []string {
	t.Helper()
	dir, err := os.Open(filepath.Join(root.Path, "mutations"))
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

// Doc 37 test 2. One unsettled write among 5,000 records yields the one UNKNOWN
// bit, wherever the listing puts it.
func TestFreshHistoryPastOldFileWallKeepsUnsettledWrite(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 5000)
	entries = append(entries, unsettledWrite(t))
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

// Each unsettled write is told by the key and the time of its own record: a
// settled write does not count, however late it is.
func TestFreshHistoryNamesEveryUnsettledWrite(t *testing.T) {
	selection, settled := settledHistoryFixture(t, 9)
	first, second := unsettledProcess(t, "unsettled-write"), unsettledProcess(t, "unsettled-write-2")
	began := time.Unix(1_800_000_000, 5_000_000)
	for name, unsettled := range map[string][]settledBytes{"none": nil, "one": {first}, "two": {first, second}} {
		t.Run(name, func(t *testing.T) {
			root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, append(slices.Clone(settled), unsettled...))
			at := func(key string, when time.Time) {
				if err := os.Chtimes(filepath.Join(root.Path, "mutations", key), when, when); err != nil {
					t.Fatal(err)
				}
			}
			for _, entry := range settled {
				at(entry.key, began.Add(time.Hour))
			}
			want := map[string]time.Time{}
			for n, entry := range unsettled {
				want[entry.key] = began.Add(time.Duration(n) * time.Minute)
				at(entry.key, want[entry.key])
			}
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if unknown, err := r.InspectFreshProcesses(context.Background(), selection); err != nil || unknown != (unsettled != nil) {
				t.Fatal(unknown, err)
			}
			if got := r.UnsettledWrites(); !maps.EqualFunc(got, want, time.Time.Equal) {
				t.Fatal(got, want)
			}
		})
	}
}

// Doc 37 test 3. A malformed record deep in the listing still refuses with the
// preserved-store code, never an unknown bit and never a pass.
func TestFreshHistoryPastOldFileWallRefusesMalformedRecord(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 5000)
	r, root := freshStoreOver(t, selection, entries)
	// The record at position 4,500 of the directory's own listing order.
	if err := os.WriteFile(filepath.Join(root.Path, "mutations", listedKeys(t, root)[4500]), []byte(`{"schemaVersion":`), 0600); err != nil {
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

// Doc 37 test 4. Output records beyond the old 64 MiB content wall qualify. That
// the inspection holds none of their bytes is checked deterministically by
// TestStreamRetainsStateNotRecordBytes.
func TestFreshHistoryPastOldByteWallQualifies(t *testing.T) {
	selection, entries, total := largeOutputTerminals(t, freshInventoryBytes+freshInventoryBytes/16)
	r, root := freshStoreOver(t, selection, entries)
	entries = nil
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || unknown {
		t.Fatalf("%d bytes of settled output: unknown=%v err=%v", total, unknown, err)
	}
	// Only names and sizes are compared here: a snapshot of the bytes would hold
	// the whole store in memory.
	var sum int64
	for _, name := range listedKeys(t, root) {
		info, err := os.Stat(filepath.Join(root.Path, "mutations", name))
		if err != nil {
			t.Fatal(err)
		}
		sum += info.Size()
	}
	if sum != total || sum <= freshInventoryBytes {
		t.Fatalf("store holds %d bytes, fixture said %d, old wall %d", sum, total, int64(freshInventoryBytes))
	}
}

// Real private storage/locks with synthetic canonical process facts. No OS
// process or actual cleanup witness is manufactured by this observation.
func TestNativeProcessRootsBorrowOriginalWriterAndPreserveRecords(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(fmt.Sprint(write), func(t *testing.T) {
			_, _, scope, intent := processFixture()
			intent.Seal.Write = write
			raw, err := encodeProcess(scope, intent)
			if err != nil {
				t.Fatal(err)
			}
			key, _ := recordKey(processIdentity(scope, intent.OperationID))
			selection := SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
			root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, []settledBytes{{key, raw}})
			before := settledNativeSnapshot(t, root.Path)
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if unknown, err := r.InspectFreshProcesses(context.Background(), selection); err != nil || unknown != write {
				t.Fatal("historical reservation blocked startup or lost its unknown observation", err)
			}
			if eligible, err := r.InspectStagingProcesses(context.Background(), selection); err != nil || eligible == write {
				t.Fatal("staging history inspection changed admission or lost original reservation", eligible, err)
			}
			if other, err := New(context.Background(), root); other != nil || err == nil {
				if other != nil {
					_ = other.Close()
				}
				t.Fatal("inspection released the original writer lock")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			settledNativePreserved(t, root.Path, before)
		})
	}
}

// The same durable UNKNOWN is observed after closing and reopening the original
// writer. Neither inspection nor a repeated admission republishes the operation.
func TestNativeScratchUnknownSurvivesWriterReopen(t *testing.T) {
	prepared := scratchPrepared(t)
	b := prepared.Binding()
	selection := SettledSelection{OwnerID: b.Identity.OwnerID, ProfileID: b.Identity.ProfileID, ComputerID: b.Identity.ComputerID}
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, nil)
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if admission, err := r.Admit(context.Background(), prepared); err != nil || admission.Status != repo.MutationAdmitted {
		t.Fatal("first admission", err)
	}
	unknown, err := prepared.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "native-workspace", Directory: domain.DirectoryIdentity{Device: "7", Inode: "23"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Save(context.Background(), unknown); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	key, err := recordKey(b.Identity)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root.Path, "mutations", key)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if eligible, err := reopened.InspectStagingProcesses(context.Background(), selection); err != nil || eligible {
		t.Fatal("unknown scratch did not fence staging", err)
	}
	loaded, err := reopened.Load(context.Background(), b.Identity)
	if err != nil || loaded == nil || loaded.Phase() != domain.OutcomeUnknown || loaded.Failure().Directory != unknown.Failure().Directory {
		t.Fatal("unknown facts lost after reopen", err)
	}
	if admission, err := reopened.Admit(context.Background(), prepared); err != nil || admission.Status != repo.MutationExisting || admission.Record.Phase() != domain.OutcomeUnknown {
		t.Fatal("original operation was readmitted", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("reopen changed original bytes", err)
	}
}

// Run the resource limit in a child so the test never changes the parent
// process or the owner's application. Fresh inspection streams its records with
// one descriptor open at a time, so a descriptor limit of 128 no longer refuses:
// 300 records are below the old file wall and would each have held a descriptor,
// and 5,000 are past that wall.
func TestFreshInventoryLowDescriptorLimitStreamsHistory(t *testing.T) {
	const childFlag = "FAROL_TEST_FRESH_LOW_FD_CHILD"
	if records := os.Getenv(childFlag); records != "" {
		count, err := strconv.Atoi(records)
		if err != nil {
			t.Fatal(err)
		}
		var limit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
		if limit.Max < 128 {
			t.Skip("host hard descriptor limit is below the test limit")
		}
		limit.Cur = 128
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
		selection, entries := settledHistoryFixture(t, count)
		entries = append(entries, unsettledWrite(t))
		root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
		before := settledNativeSnapshot(t, root.Path)
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		unknown, inspectErr := r.InspectFreshProcesses(context.Background(), selection)
		closeErr := r.Close()
		if inspectErr != nil || !unknown || closeErr != nil {
			t.Fatalf("limited inventory must stream: unknown=%v inspect=%v close=%v", unknown, inspectErr, closeErr)
		}
		settledNativePreserved(t, root.Path, before)
		return
	}
	for _, count := range []int{300, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestFreshInventoryLowDescriptorLimitStreamsHistory$")
			cmd.Env = append(os.Environ(), childFlag+"="+strconv.Itoa(count))
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("low descriptor child failed: %v\n%s", err, output)
			}
			if strings.Contains(string(output), "--- SKIP:") {
				t.Skip("child could not exercise its descriptor limit")
			}
			if !strings.Contains(string(output), "--- PASS: TestFreshInventoryLowDescriptorLimitStreamsHistory") {
				t.Fatalf("child did not report the expected test result: %s", output)
			}
		})
	}
}

// A retained write reservation is reported to a fresh start and withholds the
// staging baseline; a read reservation does neither. A closed writer refuses the
// start and withholds the baseline.
func TestFreshHistoryAndStagingBaselineFollowRetainedWrites(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(fmt.Sprint("write-", write), func(t *testing.T) {
			_, _, scope, intent := processFixture()
			selection := SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
			intent.OperationID, intent.Seal.Write = "retained-baseline", write
			raw, err := encodeProcess(scope, intent)
			if err != nil {
				t.Fatal(err)
			}
			key, err := recordKey(processIdentity(scope, intent.OperationID))
			if err != nil {
				t.Fatal(err)
			}
			root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, []settledBytes{{key: key, raw: raw}})
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if unknown, err := r.FreshHistory(context.Background(), true, selection); err != nil || unknown != write {
				t.Fatal("fresh history", unknown, err)
			}
			if baseline := r.StagingBaseline(context.Background(), selection); baseline == write {
				t.Fatal("staging baseline", baseline)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := r.FreshHistory(context.Background(), true, selection); err == nil {
				t.Fatal("closed writer inspected")
			}
			if r.StagingBaseline(context.Background(), selection) {
				t.Fatal("failed inspection gave a baseline")
			}
		})
	}
}

// The counts a start is timed at, off unless asked for: the large ones take
// minutes to write.
var freshScale = flag.String("fresh-scale", "", "record files to time a fresh start over, comma separated")

func TestFreshStartAtScale(t *testing.T) {
	for _, field := range strings.FieldsFunc(*freshScale, func(r rune) bool { return r == ',' }) {
		files, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(field, func(t *testing.T) { timeFreshStart(t, files) })
	}
}

func timeFreshStart(t *testing.T, files int) {
	// A third each of reservations, settled writes and commands with their two
	// output chunks: five files to every three records.
	selection, entries := buildSettledHistory(t, files*3/5)
	written, size := len(entries), 0
	for _, entry := range entries {
		size += len(entry.raw)
	}
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	entries = nil

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	done := make(chan struct{})
	var sampled sync.WaitGroup
	sampled.Go(func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			var now runtime.MemStats
			runtime.ReadMemStats(&now)
			peak.Store(max(peak.Load(), now.HeapAlloc))
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	})
	// What the fixture wrote reaches the disk first, so that its write-back does
	// not run under the clock.
	unix.Sync()
	var took [2]time.Duration
	for n := range took {
		started := time.Now()
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.FreshHistory(context.Background(), true, selection); err != nil {
			t.Fatal(err)
		}
		r.StagingBaseline(context.Background(), selection)
		took[n] = time.Since(started)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	sampled.Wait()
	t.Logf("SCALE files=%d bytes=%d start=%s again=%s heapBefore=%dMiB heapPeak=%dMiB", written, size, took[0], took[1], before.HeapAlloc>>20, peak.Load()>>20)
}
