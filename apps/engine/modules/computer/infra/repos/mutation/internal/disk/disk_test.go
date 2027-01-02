//go:build darwin || linux

package disk

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

// A record is created once and replaced only over the exact bytes it holds.
func TestDiskCreatesOnceAndReplacesOnlyTheExactPrevious(t *testing.T) {
	root := settledNativeFixtureForRecords(t, nil)
	d, err := OpenNative(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	record := settledRecords(1)[0]
	if raw, err := d.Read(record.key); err != nil || raw != nil {
		t.Fatal("absent record", raw, err)
	}
	if err := d.Create(record.key, record.raw); err != nil {
		t.Fatal(err)
	}
	if err := d.Create(record.key, []byte("other\n")); !errors.Is(err, fault.ErrExists) {
		t.Fatal("second create", err)
	}
	code(t, d.Replace(record.key, []byte("next\n"), []byte("other\n")), "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if err := d.Replace(record.key, []byte("next\n"), record.raw); err != nil {
		t.Fatal(err)
	}
	if raw, err := d.Read(record.key); err != nil || string(raw) != "next\n" {
		t.Fatalf("%q %v", raw, err)
	}
}
