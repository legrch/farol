//go:build darwin || linux

package handoff

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// The writer's scan refuses a step past the chain limit even where the step
// would otherwise be expected to exist.
func TestNativeHandoffScanRefusesAStepBeyondTheLimit(t *testing.T) {
	roots := nativeRoots(t)
	d := openRepo(t, roots).owner.disk.(*disk)
	writeNamed(t, roots.Chat.Path, stepName(maxSteps, "attempt"), "x", 0600)
	if err := d.inventory(context.Background(), maxSteps+2); err != nil {
		t.Fatal("the last step of the chain was refused", err)
	}
	writeNamed(t, roots.Chat.Path, stepName(maxSteps+1, "attempt"), "x", 0600)
	if err := d.inventory(context.Background(), maxSteps+2); !errors.Is(err, Unknown) {
		t.Fatal("a step beyond the limit was accepted", err)
	}
}

// A Chat root keeps names that are not handoff evidence, one per fresh session
// for instance. Their number never decides whether the store is healthy.
func TestNativeHandoffUnrelatedNamesNeverFence(t *testing.T) {
	// The totals surround the former limit on every name of the directory.
	for _, total := range []int{2175, 2176, 2177} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			ctx := context.Background()
			roots := nativeRoots(t)
			acknowledged, terminated := nativeAcknowledged(t, roots)
			// The claim and three pairs are the remaining names.
			fillUnrelated(t, roots.Chat.Path, total-7)
			recorder := openRepo(t, roots)
			step, err := recorder.PrepareHandoff(ctx, repoport.HandoffParams{
				PriorDigest: acknowledged.Digest,
				Record:      terminated,
			})
			if err != nil {
				t.Fatal(err)
			}
			head, err := step.Finalize(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := recorder.Close(); err != nil {
				t.Fatal(err)
			}
			loaded, err := openRepo(t, roots).LoadHandoff(ctx)
			if err != nil || loaded.Digest != head.Digest {
				t.Fatal("finalized terminal not reopened", err)
			}
			entries, err := os.ReadDir(roots.Chat.Path)
			if err != nil || len(entries) != total {
				t.Fatal("unexpected total, or a fence was added", len(entries), err)
			}
			if _, err := os.Lstat(filepath.Join(roots.Chat.Path, unknownName)); !os.IsNotExist(err) {
				t.Fatal("a healthy root was fenced", err)
			}
		})
	}
}

// lastBatch is a directory scan that holds one real name back until every other
// name has been returned, so only a batch after the first can deliver it. A
// filesystem gives no control over its own order.
func lastBatch(name string) func(*os.File, int) ([]string, error) {
	held := false
	return func(f *os.File, n int) ([]string, error) {
		names, err := f.Readdirnames(n)
		if index := slices.Index(names, name); index >= 0 {
			names, held = slices.Delete(names, index, index+1), true
		}
		if held && errors.Is(err, io.EOF) {
			held = false
			return []string{name}, nil
		}
		return names, err
	}
}

// brokenScan returns one real batch, then an error instead of the rest.
func brokenScan() func(*os.File, int) ([]string, error) {
	calls := 0
	return func(f *os.File, n int) ([]string, error) {
		if calls++; calls > 1 {
			return nil, unix.EIO
		}
		return f.Readdirnames(n)
	}
}

// A cancelled scan stops at the next batch and proves nothing.
func TestNativeHandoffScanStopsWhenCancelled(t *testing.T) {
	roots := nativeRoots(t)
	d := openRepo(t, roots).owner.disk.(*disk)
	fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	d.batch = func(f *os.File, n int) ([]string, error) {
		calls++
		cancel()
		return f.Readdirnames(n)
	}
	if err := d.inventory(ctx, 1); !errors.Is(err, Unknown) || calls != 1 {
		t.Fatal("a cancelled scan went on", calls, err)
	}
	calls = 0
}

func TestNativeHandoffScanReadsEveryBatch(t *testing.T) {
	// Load reads step one as missing and scans for anything that contradicts it.
	for _, name := range []string{stepName(9, "attempt"), stepName(9, "commit"), "chat-handoff-unrecognized.tmp", "chat-handoff-1.attempt", stepName(maxSteps+1, "attempt")} {
		t.Run(name, func(t *testing.T) {
			roots := nativeRoots(t)
			repository := openRepo(t, roots)
			fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
			repository.owner.disk.(*disk).batch = lastBatch(name)
			if _, err := repository.LoadHandoff(context.Background()); err != nil {
				t.Fatal("a healthy root was refused", err)
			}
			writeNamed(t, roots.Chat.Path, name, "x", 0600)
			if _, err := repository.LoadHandoff(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("a name of a later batch was missed", err)
			}
		})
	}
	// The fence and a step beyond the limit have other guards on the way
	// through Load, so the scan is asked directly.
	for _, name := range []string{unknownName, stepName(maxSteps+1, "commit")} {
		t.Run("scan/"+name, func(t *testing.T) {
			roots := nativeRoots(t)
			d := openRepo(t, roots).owner.disk.(*disk)
			fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
			d.batch = lastBatch(name)
			writeNamed(t, roots.Chat.Path, name, "UNKNOWN", 0600)
			if err := d.inventory(context.Background(), maxSteps+2); !errors.Is(err, Unknown) {
				t.Fatal("a name of a later batch was missed", err)
			}
		})
	}
}

// A scan that did not reach the end of the directory proves nothing about it.
func TestNativeHandoffScanFailureIsUnknown(t *testing.T) {
	for name, scan := range map[string]func() func(*os.File, int) ([]string, error){
		"midway": brokenScan,
		"close": func() func(*os.File, int) ([]string, error) {
			return func(f *os.File, n int) ([]string, error) {
				names, err := f.Readdirnames(n)
				if errors.Is(err, io.EOF) {
					if closed := f.Close(); closed != nil {
						return nil, closed
					}
				}
				return names, err
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			roots := nativeRoots(t)
			repository := openRepo(t, roots)
			fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
			repository.owner.disk.(*disk).batch = scan()
			if _, err := repository.LoadHandoff(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("a partial scan was trusted", err)
			}
			if _, err := os.Lstat(filepath.Join(roots.Chat.Path, unknownName)); err != nil {
				t.Fatal("the store was not fenced", err)
			}
		})
	}
}
