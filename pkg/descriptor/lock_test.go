//go:build darwin || linux

package descriptor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFlockWaitsForAPredecessorOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claim")
	open := func() int {
		file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		return int(file.Fd())
	}
	holder, asker := open(), open()
	if err := Flock(context.Background(), holder, unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	// Nothing to wait for: refused at once, as a holder.
	began := time.Now()
	if err := Flock(context.Background(), asker, unix.LOCK_EX); !Held(err) || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
	// A predecessor that stays: refused as a holder once the wait is over.
	began = time.Now()
	waiting := AwaitPredecessor(context.Background(), began.Add(100*time.Millisecond))
	if err := Flock(waiting, asker, unix.LOCK_EX); !Held(err) || time.Since(began) < 100*time.Millisecond {
		t.Fatal(err, time.Since(began))
	}
	// One that ends is waited out.
	time.AfterFunc(100*time.Millisecond, func() { _ = unix.Flock(holder, unix.LOCK_UN) })
	if err := Flock(AwaitPredecessor(context.Background(), time.Now().Add(5*time.Second)), asker, unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}
