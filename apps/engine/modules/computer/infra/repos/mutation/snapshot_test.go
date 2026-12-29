//go:build darwin || linux

package mutation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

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

// Staging keeps its own bound: the 128-record limit is not a fresh-start wall
// and was not lifted with it.
func TestStagingInspectionKeepsItsRecordBound(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 129)
	r, root := freshStoreOver(t, selection, entries)
	before := settledNativeSnapshot(t, root.Path)
	unknown, err := r.InspectFreshProcesses(context.Background(), selection)
	if err != nil || unknown {
		t.Fatalf("fresh: unknown=%v err=%v", unknown, err)
	}
	if eligible, err := r.InspectStagingProcesses(context.Background(), selection); err == nil || eligible {
		t.Fatalf("staging past its bound: eligible=%v err=%v", eligible, err)
	}
	settledNativePreserved(t, root.Path, before)
}
