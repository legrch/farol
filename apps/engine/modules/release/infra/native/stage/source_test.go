//go:build darwin || linux

package stage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalReadsTheWholeFileWithoutChangingIt(t *testing.T) {
	for _, mode := range []os.FileMode{0600, 0644} {
		t.Run(mode.String(), func(t *testing.T) {
			path := filepath.Join(privateRoot(t), "archive")
			want := []byte("0123456789")
			if err := os.WriteFile(path, want, mode); err != nil {
				t.Fatal(err)
			}
			body, err := New().OpenLocal(t.Context(), path, int64(len(want)))
			if err != nil || body == nil {
				t.Fatalf("open: %v", err)
			}
			var got []byte
			buf := make([]byte, 3)
			for len(got) < len(want) {
				n, whole, err := body.Read(buf)
				if err != nil || n <= 0 || n > len(buf) {
					t.Fatalf("read: n=%d whole=%v err=%v", n, whole, err)
				}
				got = append(got, buf[:n]...)
				if whole != (len(got) == len(want)) {
					t.Fatalf("whole=%v after %d bytes", whole, len(got))
				}
			}
			if err := body.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("read %q, want %q", got, want)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(after, want) {
				t.Fatalf("source changed: %q %v", after, err)
			}
		})
	}
}

func TestLocalRejectsSizeMismatchAndEmptyFile(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		size int64
	}{
		{"too short", []byte("abc"), 4},
		{"too long", []byte("abcd"), 3},
		{"empty", nil, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(privateRoot(t), "archive")
			if err := os.WriteFile(path, test.data, 0600); err != nil {
				t.Fatal(err)
			}
			body, err := New().OpenLocal(t.Context(), path, test.size)
			if body != nil {
				_ = body.Close()
			}
			if err == nil {
				t.Fatal("expected refusal")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(after, test.data) {
				t.Fatalf("source changed: %q %v", after, err)
			}
		})
	}
}

func TestLocalHonorsCancellation(t *testing.T) {
	path := filepath.Join(privateRoot(t), "archive")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	body, err := New().OpenLocal(ctx, path, 3)
	if err != nil || body == nil {
		cancel()
		t.Fatalf("open: %v", err)
	}
	cancel()
	_, whole, err := body.Read(make([]byte, 3))
	if err == nil || whole {
		t.Fatalf("cancelled read: whole=%v err=%v", whole, err)
	}
	if err := body.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestLocalRejectsAliasesAndHardlinks(t *testing.T) {
	for _, scenario := range []string{"symlink", "parent alias", "hardlink"} {
		t.Run(scenario, func(t *testing.T) {
			root := privateRoot(t)
			path := filepath.Join(root, "archive")
			if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
				t.Fatal(err)
			}
			selected := filepath.Join(root, "selected")
			switch scenario {
			case "symlink":
				if err := os.Symlink(path, selected); err != nil {
					t.Fatal(err)
				}
			case "parent alias":
				alias := filepath.Join(root, "alias")
				if err := os.Symlink(root, alias); err != nil {
					t.Fatal(err)
				}
				selected = filepath.Join(alias, "archive")
			case "hardlink":
				if err := os.Link(path, selected); err != nil {
					t.Fatal(err)
				}
			}
			body, err := New().OpenLocal(t.Context(), selected, 3)
			if body != nil {
				_ = body.Close()
			}
			if err == nil {
				t.Fatal("accepted an alias")
			}
		})
	}
}

func TestLocalRejectsReplacementAndMutationDuringRead(t *testing.T) {
	for _, scenario := range []string{"same-byte replacement", "mutation"} {
		t.Run(scenario, func(t *testing.T) {
			root := privateRoot(t)
			path := filepath.Join(root, "archive")
			if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
				t.Fatal(err)
			}
			body, err := New().OpenLocal(t.Context(), path, 6)
			if err != nil || body == nil {
				t.Fatalf("open: %v", err)
			}
			n, whole, err := body.Read(make([]byte, 2))
			if err != nil || n != 2 || whole {
				t.Fatalf("first read: %d %v %v", n, whole, err)
			}
			if scenario == "same-byte replacement" {
				other := filepath.Join(root, "other")
				if err := os.WriteFile(other, []byte("abcdef"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(other, path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("ABCDEF"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, whole, err := body.Read(make([]byte, 2)); err == nil || whole {
				t.Fatalf("changed source read: whole=%v err=%v", whole, err)
			}
			if err := body.Close(); err == nil {
				t.Fatal("closed a changed source successfully")
			}
		})
	}
}

func TestLocalPropagatesCloseFailure(t *testing.T) {
	path := filepath.Join(privateRoot(t), "archive")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	stage := New()
	stage.system.close = func(file *os.File) error {
		if err := file.Close(); err != nil {
			return err
		}
		return os.ErrInvalid
	}
	body, err := stage.OpenLocal(t.Context(), path, 3)
	if err != nil || body == nil {
		t.Fatalf("open: %v", err)
	}
	if err := body.Close(); err == nil {
		t.Fatal("lost close failure")
	}
}

func TestCheckLocalReadOnly(t *testing.T) {
	for _, scenario := range []string{"valid", "group writable", "digest mismatch", "cancelled", "cancel on close", "close failure", "identity change"} {
		t.Run(scenario, func(t *testing.T) {
			root := privateRoot(t)
			path := filepath.Join(root, "archive")
			data := []byte("selected archive")
			if err := os.WriteFile(path, data, 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
			want := archiveOf(string(data))
			s := New()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch scenario {
			case "group writable":
				if err := os.Chmod(path, 0664); err != nil {
					t.Fatal(err)
				}
			case "digest mismatch":
				want.SHA256 = archiveOf("different bytes").SHA256
			case "cancelled":
				cancel()
			case "cancel on close":
				s.system.close = func(file *os.File) error { cancel(); return file.Close() }
			case "close failure":
				s.system.close = func(file *os.File) error { _ = file.Close(); return os.ErrInvalid }
			case "identity change":
				originalRead := s.system.read
				s.system.read = func(fd int, buf []byte, offset int64) (int, error) {
					n, err := originalRead(fd, buf, offset)
					if chmodErr := os.Chmod(path, 0600); chmodErr != nil {
						t.Fatal(chmodErr)
					}
					return n, err
				}
			}
			err := s.CheckLocal(ctx, path, want)
			if (err == nil) != (scenario == "valid") {
				t.Fatalf("CheckLocal: %v", err)
			}
			entries, readErr := os.ReadDir(root)
			if readErr != nil || len(entries) != 1 || entries[0].Name() != "archive" {
				t.Fatalf("directory changed: %v %v", entries, readErr)
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil || !bytes.Equal(got, data) {
				t.Fatalf("archive changed: %q %v", got, readErr)
			}
		})
	}
}

func TestLocalRejectsGroupWritableArchive(t *testing.T) {
	path := filepath.Join(privateRoot(t), "archive")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0664); err != nil {
		t.Fatal(err)
	}
	body, err := New().OpenLocal(t.Context(), path, 3)
	if body != nil {
		_ = body.Close()
	}
	if err == nil {
		t.Fatal("accepted group writable source")
	}
}
