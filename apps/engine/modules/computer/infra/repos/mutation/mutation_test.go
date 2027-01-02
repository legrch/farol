//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

func settledNativeFixtureForRecords(t *testing.T, entries []settledBytes) Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	// Supply the existing writer lock.
	if err := os.WriteFile(filepath.Join(path, writerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	root := Root{
		Path:     path,
		Device:   uint64(s.Dev),
		Inode:    s.Ino,
		OwnerUID: s.Uid,
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(path, "mutations", e.key), e.raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type settledNativeOriginal struct {
	stat unix.Stat_t
	raw  []byte
	link string
}

func settledNativeSnapshot(t *testing.T, root string) map[string]settledNativeOriginal {
	t.Helper()
	result := make(map[string]settledNativeOriginal)
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		var original settledNativeOriginal
		if err := unix.Lstat(path, &original.stat); err != nil {
			return err
		}
		switch uint32(original.stat.Mode) & unix.S_IFMT {
		case unix.S_IFREG:
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			original.raw = raw
		case unix.S_IFLNK:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			original.link = link
		}
		result[path] = original
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func settledNativePreserved(t *testing.T, root string, before map[string]settledNativeOriginal) {
	t.Helper()
	after := settledNativeSnapshot(t, root)
	if len(before) != len(after) {
		t.Fatal("inspection changed namespace")
	}
	for path, original := range before {
		current, ok := after[path]
		if !ok || !descriptor.Stable(original.stat, current.stat) || !bytes.Equal(original.raw, current.raw) || original.link != current.link {
			t.Fatal("inspection changed or replaced an original", filepath.Base(path))
		}
	}
}

func streamFixture(t *testing.T, records int, prepare ...func(mutations string)) (*nativeSettledObservation, Root, []settledBytes, SettledSelection) {
	t.Helper()
	selection, entries := settledHistoryFixture(t, records)
	root := settledNativeFixtureForRecords(t, entries)
	for _, f := range prepare {
		f(filepath.Join(root.Path, "mutations"))
	}
	d, err := openNativeMode(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.close() })
	return &nativeSettledObservation{
		d:   d,
		ctx: context.Background(),
	}, root, entries, selection
}
