//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

var closedInspectionNative = flag.Bool("chat-closed-inspection-native", false, "run disposable closed Chat inspection on the Lead native lane")

// Authored for the Lead only; not run by this writer. Fixtures are retained,
// disposable roots, with no installed profile, application or provider access.
func TestClosedInspectionNativeLifecycleRetainsClaimAndPreservesBytes(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("requires explicit Lead native lane")
	}
	root, raw := nativeInspectionFixture(t, inspectionEmptyRecord())
	before := nativeInspectionInventory(t, root.Path)
	callbackErr := errors.New("caller stopped")
	for _, stop := range []bool{false, true} {
		calls := 0
		err := WithClosedInspection(context.Background(), root, scope, inspectionLimits, func(v ClosedInspection) error {
			calls++
			if v.Root != root.identity() || v.Scope != scope || v.Revision != 0 {
				t.Fatal("wrong metadata")
			}
			if d, err := openInspectionDisk(context.Background(), root); err == nil {
				d.close()
				t.Fatal("callback lost claim lock")
			}
			if stop {
				return callbackErr
			}
			return nil
		})
		if calls != 1 || !stop && err != nil || stop && !errors.Is(err, callbackErr) {
			t.Fatal("callback outcome differs", calls, err)
		}
		assertNativeInspectionInventory(t, before, nativeInspectionInventory(t, root.Path))
		d, err := openInspectionDisk(context.Background(), root)
		if err != nil {
			t.Fatal("claim leaked", err)
		}
		if err := d.close(); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(filepath.Join(root.Path, snapshotName))
	if err != nil || string(stored) != string(raw) {
		t.Fatal("snapshot changed", err)
	}
}

func TestClosedInspectionNativeLifecycleRejectsCallbackChangesAndRelocation(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("requires explicit Lead native lane")
	}
	for _, kind := range []string{"same-byte-replacement", "claim-change", "relocation", "cancelled"} {
		if !t.Run(kind, func(t *testing.T) {
			root, raw := nativeInspectionFixture(t, inspectionEmptyRecord())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := WithClosedInspection(ctx, root, scope, inspectionLimits, func(ClosedInspection) error {
				path := filepath.Join(root.Path, snapshotName)
				switch kind {
				case "same-byte-replacement":
					if err := os.Rename(path, path+".retained"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
				case "claim-change":
					if err := os.WriteFile(filepath.Join(root.Path, claimName), []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				case "relocation":
					if err := os.Rename(root.Path, root.Path+".fixed-archive"); err != nil {
						t.Fatal(err)
					}
				case "cancelled":
					cancel()
				}
				return nil
			})
			if err == nil {
				t.Fatal("changed/cancelled observation qualified")
			}
			path := root.Path
			if kind == "relocation" {
				path += ".fixed-archive"
			}
			if _, err := os.Lstat(filepath.Join(path, claimName)); err != nil {
				t.Fatal("claim removed", err)
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

// Authored only. The Lead's explicit native flag is required; all fixtures are
// disposable retained roots and never installed profiles or runtime owners.
func TestInterruptedRetirementNativeLifecycleClaimCopyAndReadOnly(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane")
	}
	root, _ := nativeInspectionFixture(t, interruptedRetirementPureRecord())
	before := nativeInspectionInventory(t, root.Path)
	if l, err := AcquireClosedInspection(context.Background(), root, scope, inspectionLimits); l != nil || !errors.Is(err, Refused) {
		if l != nil {
			l.Close()
		}
		t.Fatal("ordinary inspector admitted retired scope", err)
	}
	l, err := AcquireInterruptedRetirementInspection(context.Background(), root, scope, inspectionLimits)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if other, err := AcquireInterruptedRetirementInspection(context.Background(), root, scope, inspectionLimits); err == nil {
		other.Close()
		t.Fatal("claim was not retained")
	}
	v, err := l.Observation()
	if err != nil || v.Retirement == nil || v.Retirement.Scope != scope || v.Retirement.Root != root.identity() || v.Revision != 1 {
		t.Fatal("retirement observation differs", err)
	}
	v.Retirement.Scope.BackendGeneration = "changed"
	v.Retirement.Turns = append(v.Retirement.Turns, journal.RetirementTurn{})
	again, err := l.Observation()
	if err != nil || again.Retirement.Scope != scope || len(again.Retirement.Turns) != 0 || l.Verify() != nil {
		t.Fatal("copy or final verification failed", err)
	}
	if l.Close() != nil || l.Close() != nil {
		t.Fatal("close failed")
	}
	assertNativeInspectionInventory(t, before, nativeInspectionInventory(t, root.Path))
	if _, err := l.Observation(); err == nil {
		t.Fatal("closed lease exposed retirement")
	}
}

func TestInterruptedRetirementNativeLifecycleLateChangesSticky(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane")
	}
	for _, kind := range []string{"snapshot-replacement", "claim-replacement", "relocation", "cancelled"} {
		if !t.Run(kind, func(t *testing.T) {
			root, _ := nativeInspectionFixture(t, interruptedRetirementPureRecord())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l, err := AcquireInterruptedRetirementInspection(ctx, root, scope, inspectionLimits)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			switch kind {
			case "snapshot-replacement", "claim-replacement":
				name := snapshotName
				if kind == "claim-replacement" {
					name = claimName
				}
				path := filepath.Join(root.Path, name)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "relocation":
				if err := os.Rename(root.Path, root.Path+".retained"); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			first := l.Verify()
			if kind == "relocation" {
				if err := os.Rename(root.Path+".retained", root.Path); err != nil {
					t.Fatal(err)
				}
			}
			if first == nil || l.Verify() != first {
				t.Fatal("late failure not sticky", first)
			}
			if _, err := l.Observation(); err == nil {
				t.Fatal("failed lease exposed retirement")
			}
			if l.Close() != nil || l.Close() != nil {
				t.Fatal("close failed")
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}
