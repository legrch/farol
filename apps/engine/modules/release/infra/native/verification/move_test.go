//go:build darwin || (linux && farol_linux_desk)

package verification

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	verificationdomain "github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

func TestPlaceHeldBundle(t *testing.T) {
	// Empty farol.tree-digest/v2 vector from the independent tree fixtures.
	const digest = "f243c18a765ab113276bdd73d5bb5c7646608045e484acddfa0f11497dd85dc0"
	const id = "0123456789abcdef0123456789abcdef"
	for _, scenario := range []string{"success", "nested", "contents changed", "lease changed", "conflict", "fence error", "parent replaced", "source replaced"} {
		t.Run(scenario, func(t *testing.T) {
			b := newBench(t, []byte("archive"), wrote, "")
			root := b.root
			if scenario == "nested" {
				// Keep the archive and extraction inside the download, but stage at root.
				root = filepath.Dir(b.root)
				nested := filepath.Join(root, "download-"+id)
				if err := os.Rename(b.root, nested); err != nil {
					t.Fatal(err)
				}
				b.handle = filepath.Join(nested, filepath.Base(filepath.Dir(b.handle)), filepath.Base(b.handle))
				b.root = nested
			}
			x := b.begin(t)
			source := filepath.Join(x.path, verificationdomain.App)
			if err := os.Mkdir(source, 0o755); err != nil {
				t.Fatal(err)
			}

			if err := x.PinBundle(); err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if x.bundle != nil {
					_ = x.bundle.Close()
					x.folder.close()
					x.parent.close()
				}
			})
			x.Close() // Verify closes the archive before handing over the extraction.
			if !x.SameBundle() {
				t.Fatal("closing the archive released the bundle")
			}
			parent := filepath.Join(root, id)
			if err := os.Mkdir(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(parent, "staged.app")
			if scenario == "conflict" {
				write(t, filepath.Join(destination, "foreign"), []byte("foreign"))
			}
			fenceCalls := 0
			fence := func(context.Context) error {
				fenceCalls++
				switch scenario {
				case "contents changed":
					write(t, filepath.Join(source, "replacement"), []byte("different"))
				case "lease changed":
					write(t, filepath.Join(x.path, lease.File), []byte("{}"))
				case "fence error":
					return errors.New("fence refused")
				case "parent replaced":
					if err := os.Rename(parent, parent+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(parent, 0o700); err != nil {
						t.Fatal(err)
					}
				case "source replaced":
					if err := os.Rename(source, source+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(source, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			err = x.Place(t.Context(), root, id, digest, fence)
			success := scenario == "success" || scenario == "nested"
			if success || scenario == "contents changed" {
				if (err == nil) != success {
					t.Fatalf("unexpected placement result: %v", err)
				}
				placed, err := os.Stat(destination)
				if err != nil || !os.SameFile(original, placed) {
					t.Fatalf("destination is not the held inode: %v", err)
				}
				if _, err := os.Lstat(source); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("source still present: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("placement accepted a changed or conflicting state")
				}
				keptSource := source
				if scenario == "source replaced" {
					keptSource += ".old"
				}
				kept, statErr := os.Stat(keptSource)
				if statErr != nil || !os.SameFile(original, kept) {
					t.Fatalf("original source was moved or replaced: %v", statErr)
				}
				if scenario == "conflict" {
					data, err := os.ReadFile(filepath.Join(destination, "foreign"))
					if err != nil || string(data) != "foreign" {
						t.Fatalf("foreign destination changed: %q, %v", data, err)
					}
				} else if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("destination appeared before admission: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(x.path, lease.File)); err != nil {
				t.Fatalf("lease disappeared before removal: %v", err)
			}
			before := fenceCalls
			if err := x.Place(t.Context(), root, id, digest, fence); err == nil || fenceCalls != before {
				t.Fatalf("second placement was admitted: err=%v, fence calls=%d -> %d", err, before, fenceCalls)
			}
			if success {
				if err := x.Remove(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(filepath.Join(x.path, lease.File)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("lease remained after removal: %v", err)
				}
				again := b.begin(t)
				if err := again.Remove(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
