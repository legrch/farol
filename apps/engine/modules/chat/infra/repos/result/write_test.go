//go:build darwin || linux

package result

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

func TestNativeResultBoundsAcrossLifetimesNoEviction(t *testing.T) {
	root := nativeResultRoot(t)
	limits := Limits{
		Results:     2,
		ResultBytes: 4,
		TotalBytes:  5,
	}
	n := nativeResultOwner(t, root, scopeFixture(), limits, "create")
	q := requestFixture()
	q.Payload = []byte{0, 255, 1, 2}
	r := nativeResultRetain(t, n, q)
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	scope := scopeFixture()
	scope.BackendGeneration = "next"
	next := nativeResultOwner(t, root, scope, limits, "open")
	newQ := q
	newQ.Binding.BackendGeneration = "next"
	newQ.Payload = []byte{1, 2}
	if _, err := next.RetainResult(context.Background(), newQ); !errors.Is(err, Capacity) {
		t.Fatal("old bytes escaped capacity", err)
	}
	newQ.Payload = nil
	nativeResultRetain(t, next, newQ)
	newQ.Binding.OperationID = "third"
	if _, err := next.RetainResult(context.Background(), newQ); !errors.Is(err, Capacity) {
		t.Fatal("empty record escaped count", err)
	}
	if _, err := next.ReadResult(context.Background(), resultReadFixture(r)); err != nil {
		t.Fatal("capacity evicted result", err)
	}
}

func TestNativeResultLateFenceAfterKnownCommitPersistsAndClosePreserves(t *testing.T) {
	root := nativeResultRoot(t)
	n := nativeResultOwner(t, root, scopeFixture(), TextLimits(), "create")
	q := requestFixture()
	r := nativeResultRetain(t, n, q)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.FenceResults(cancelled); err != nil {
		t.Fatal("late fence", err)
	}
	marker := filepath.Join(root.Path, resultChild, resultUnknown)
	raw, err := os.ReadFile(marker)
	if err != nil || string(raw) != "UNKNOWN" {
		t.Fatal("marker not durable readback", err)
	}
	var before unix.Stat_t
	if err := unix.Lstat(marker, &before); err != nil {
		t.Fatal(err)
	}
	if err := n.FenceResults(context.Background()); err != nil {
		t.Fatal(err)
	}
	var after unix.Stat_t
	if err := unix.Lstat(marker, &after); err != nil || !descriptor.Stable(before, after) {
		t.Fatal("fence rewrote marker", err)
	}
	if _, err := n.ReadResult(context.Background(), resultReadFixture(r)); !errors.Is(err, Unknown) {
		t.Fatal("late outcome returned bytes", err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{resultClaim, resultUnknown, resultKey(q) + ".attempt", resultKey(q) + ".commit"} {
		if _, err := os.Lstat(filepath.Join(root.Path, resultChild, name)); err != nil {
			t.Fatal("close removed evidence", err)
		}
	}
	if opened, err := NewNative(context.Background(), context.Background(), root, scopeFixture(), TextLimits(), "open"); opened != nil || !errors.Is(err, Unknown) {
		t.Fatal("late marker reopened", err)
	}
}
