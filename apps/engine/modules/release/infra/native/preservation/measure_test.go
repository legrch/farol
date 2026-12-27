//go:build darwin || linux

package preservation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Fixed from Node 24 JSON.stringify and crypto over the same four entries.
func TestFingerprintBindsPreflight(t *testing.T) {
	root, f := inventoryFixture(t)
	dir := filepath.Join(root, "dir")
	file := filepath.Join(dir, "file")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	before, err := inventory(ctx, f, root, &budget{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := fingerprint(ctx, f, root, before)
	if err != nil || got != "cabada2f287df374219a1aa46e9ef1e544452590ff8d4be4cdeb6b137814b873" {
		t.Fatal(got, err)
	}
	if _, err := fingerprint(ctx, f, root, before[:len(before)-1]); err == nil {
		t.Fatal("accepted incomplete inventory")
	}
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file + ".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprint(ctx, f, root, before); err == nil {
		t.Fatal("accepted a replacement with identical bytes")
	}
}

type outputFunc func([]byte) (int, error)

func (fn outputFunc) Write(b []byte) (int, error) { return fn(b) }

func TestReadFileStopsOnChangedInput(t *testing.T) {
	for _, change := range []string{"cancel", "replace", "short write", "none"} {
		t.Run(change, func(t *testing.T) {
			root, f := inventoryFixture(t)
			path := filepath.Join(root, "data")
			if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writes := 0
			_, err := walkInventory(ctx, f, root, &budget{}, func(chain []inventoryFrame, item entry) error {
				if item.path == "" {
					return nil
				}
				_, err := readFile(ctx, chain, item, make([]byte, 3), outputFunc(func(b []byte) (int, error) {
					writes++
					switch change {
					case "cancel":
						cancel()
					case "replace":
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
							t.Fatal(err)
						}
					case "short write":
						return len(b) - 1, nil
					}
					return len(b), nil
				}))
				return err
			})
			if change == "none" {
				if err != nil || writes != 2 {
					t.Fatal(writes, err)
				}
			} else if err == nil || writes != 1 {
				t.Fatal(writes, err)
			}
		})
	}
}
