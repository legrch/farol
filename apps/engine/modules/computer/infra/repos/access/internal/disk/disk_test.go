package disk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/closeprobe"
)

func TestOpenDiskConstructorFailureClosesOnlyAcquiredDescriptions(t *testing.T) {
	for _, kind := range []string{"directory-mode", "lock-symlink", "lock-mode", "competing-owner"} {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lost=%t", kind, lost), func(t *testing.T) {
				root, home := closeprobe.PrivateRoot(t), t.TempDir()
				first := []byte("first snapshot")
				holder, err := Open(context.Background(), root, Native())
				if err != nil {
					t.Fatal("control owner did not open")
				}
				defer holder.Close()
				if err := holder.Create(first); err != nil {
					t.Fatal("control owner did not create")
				}
				if kind != "competing-owner" {
					if err := holder.Close(); err != nil {
						t.Fatal("control owner did not close")
					}
				}
				lock := filepath.Join(root, LockName)
				switch kind {
				case "directory-mode":
					if err := os.Chmod(root, 0750); err != nil {
						t.Fatal("mode setup failed")
					}
				case "lock-symlink":
					if err := os.Remove(lock); err != nil {
						t.Fatal("lock fixture removal failed")
					}
					if err := os.Symlink(filepath.Join(home, "foreign"), lock); err != nil {
						t.Fatal("lock fixture symlink failed")
					}
				case "lock-mode":
					if err := os.Chmod(lock, 0644); err != nil {
						t.Fatal("lock mode setup failed")
					}
				}
				borrowed, err := os.CreateTemp(home, "borrowed-")
				if err != nil {
					t.Fatal("borrowed control unavailable")
				}
				defer borrowed.Close()
				p := closeprobe.New(t)
				lockCause, dirCause := &closeprobe.Receipt{Owner: "lock"}, &closeprobe.Receipt{Owner: "directory"}
				if lost {
					p.FDCauses = []error{lockCause, dirCause}
				}
				operations := Native()
				operations.CloseFD, operations.CloseFile = p.CloseFD, p.CloseFile
				d, err := Open(context.Background(), root, operations)
				if d != nil {
					d.Close()
					t.Fatal("unsafe constructor returned an owner")
				}
				count := 2
				if kind == "directory-mode" || kind == "lock-symlink" {
					count = 1
				}
				if fault.OutcomeUnknown(err) || len(p.FDs) != count {
					t.Fatal("constructor did not close exactly what it acquired")
				}
				closeprobe.SafeStoreError(t, err)
				if lost && (!errors.Is(err, lockCause) || (count == 2 && !errors.Is(err, dirCause))) {
					t.Fatal("constructor discarded a cleanup cause")
				}
				if kind == "lock-symlink" && !errors.Is(err, unix.ELOOP) {
					t.Fatal("lock open cause lost")
				}
				if kind == "competing-owner" {
					if !errors.Is(err, unix.EWOULDBLOCK) {
						t.Fatal("lock contention cause lost")
					}
					if raw, err := holder.Read(); err != nil || !bytes.Equal(raw, first) {
						t.Fatal("competing cleanup disturbed original owner")
					}
					other, err := Open(context.Background(), root, Native())
					if other != nil {
						other.Close()
						t.Fatal("foreign lock was released")
					}
					if err == nil {
						t.Fatal("foreign lock no longer protects the store")
					}
				}
				if _, err := borrowed.Write([]byte("still owned by caller")); err != nil {
					t.Fatal("cleanup touched a borrowed handle")
				}
			})
		}
	}
}
