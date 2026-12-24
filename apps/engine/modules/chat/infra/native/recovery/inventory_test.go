//go:build darwin || linux

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestInventoryHoldsTheTaskAndInventoriesTheRoots(t *testing.T) {
	task := recovery.RecoveryRoot(recoveryRoot(t, "", "task"))
	visits := 0
	if err := (Inventory{}).WithTask(context.Background(), task, func() error { visits++; return nil }); err != nil || visits != 1 {
		t.Fatal(err, visits)
	}
	other := task
	other.Inode++
	if err := (Inventory{}).WithTask(context.Background(), other, func() error { t.Fatal("visited"); return nil }); !refused(err) {
		t.Fatal(err)
	}
	if err := (Inventory{}).Namespaces(context.Background(), task, task, task, 0); !refused(err) {
		t.Fatal(err)
	}
}
