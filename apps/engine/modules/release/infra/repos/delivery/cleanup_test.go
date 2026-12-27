//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"golang.org/x/sys/unix"
)

func TestCleanLocal(t *testing.T) {
	const name = "farol-update-verify-Ab1234"
	for _, scenario := range []string{"with app", "without app", "swapped download", "swapped extraction", "different lease", "spawning", "live child", "oversized pid"} {
		t.Run(scenario, func(t *testing.T) {
			root := updateRoot(t)
			download := filepath.Join(root, "download-"+id)
			extraction := filepath.Join(download, name)
			handle := filepath.Join(download, "github-updates", "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip")
			if err := os.MkdirAll(filepath.Dir(handle), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(handle, []byte("archive"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(extraction, 0700); err != nil {
				t.Fatal(err)
			}
			if scenario == "with app" {
				if err := os.Mkdir(filepath.Join(extraction, "Farol.app"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			started := "Sat Dec 26 12:00:00 2026"
			leaseHandle := handle
			if scenario == "different lease" {
				leaseHandle += "-different"
			}
			l := lease.New(lease.Child{PID: int64(os.Getppid()), Started: &started}, leaseHandle, nil, time.Now().UnixMilli())
			switch scenario {
			case "without app":
				l = l.Announce(l.UpdatedAt).List(2147483646, l.UpdatedAt).Announce(l.UpdatedAt).List(2147483647, l.UpdatedAt)
			case "live child":
				l = l.Announce(l.UpdatedAt).List(int64(os.Getpid()), l.UpdatedAt)
			case "oversized pid":
				l = l.Announce(l.UpdatedAt).List(1<<32+3, l.UpdatedAt)
			case "spawning":
				l = l.Announce(l.UpdatedAt)
			}
			raw, err := l.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := lease.Decode(raw); !ok {
				t.Fatal("invalid fixture lease")
			}
			if err := os.WriteFile(filepath.Join(extraction, lease.File), raw, 0600); err != nil {
				t.Fatal(err)
			}
			pinned, err := os.Open(extraction)
			if err != nil {
				t.Fatal(err)
			}
			defer pinned.Close()
			if scenario == "swapped download" {
				if err := os.Rename(download, download+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(extraction, 0700); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "swapped extraction" {
				if err := os.Rename(extraction, extraction+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(extraction, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "swapped download" || scenario == "swapped extraction" {
				if err := os.WriteFile(filepath.Join(extraction, lease.File), raw, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(extraction, "sentinel"), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r := New()
			unlink := r.system.unlink
			leaseUnlinked := false
			r.system.unlink = func(at int, entry string, flags int) error {
				if entry == lease.File && flags != unix.AT_REMOVEDIR {
					entries, err := os.ReadDir(extraction)
					if err != nil || len(entries) != 1 || entries[0].Name() != lease.File {
						t.Fatalf("lease not last: %v %v", entries, err)
					}
					leaseUnlinked = true
				}
				return unlink(at, entry, flags)
			}
			err = r.cleanLocal(context.Background(), root, pinned, name, handle, os.Getppid())
			if scenario == "with app" || scenario == "without app" {
				if err != nil || !leaseUnlinked {
					t.Fatalf("clean: lease=%v err=%v", leaseUnlinked, err)
				}
				if _, err := os.Lstat(extraction); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("extraction remains: %v", err)
				}
				if err := r.cleanLocal(context.Background(), root, pinned, name, handle, os.Getppid()); err == nil {
					t.Fatal("cleanup replay accepted")
				}
				return
			}
			if err == nil || leaseUnlinked {
				t.Fatal("unproved cleanup accepted")
			}
			got, err := os.ReadFile(filepath.Join(extraction, lease.File))
			if err != nil || string(got) != string(raw) {
				t.Fatalf("lease changed: %q %v", got, err)
			}
			if scenario == "swapped download" || scenario == "swapped extraction" {
				got, err = os.ReadFile(filepath.Join(extraction, "sentinel"))
				if err != nil || string(got) != "foreign" {
					t.Fatalf("foreign content changed: %q %v", got, err)
				}
			}
		})
	}
}
