//go:build unix

package verification

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedTakesOnlyTheReviewedFile(t *testing.T) {
	for name, row := range map[string]struct {
		change func(path string) error
		taken  bool
	}{
		"the reviewed file":     {func(string) error { return nil }, true},
		"other bytes":           {func(path string) error { return os.WriteFile(path, []byte("other"), 0o700) }, false},
		"a group can write":     {func(path string) error { return os.Chmod(path, 0o720) }, false},
		"a second name":         {func(path string) error { return os.Link(path, path+".x") }, false},
		"larger than its bound": {func(path string) error { return os.Truncate(path, maxExtractorBytes+1) }, false},
		"empty":                 {func(path string) error { return os.Truncate(path, 0) }, false},
		"not there":             {os.Remove, false},
		"a link": {func(path string) error {
			if err := os.Rename(path, path+".x"); err != nil {
				return err
			}
			return os.Symlink(path+".x", path)
		}, false},
	} {
		path := filepath.Join(t.TempDir(), "extractor")
		if err := os.WriteFile(path, []byte("reviewed"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := row.change(path); err != nil {
			t.Fatal(err)
		}
		if data, err := pinned(path, sum([]byte("reviewed"))); (err == nil) != row.taken || (string(data) == "reviewed") != row.taken {
			t.Errorf("%s: %q %v", name, data, err)
		}
	}
	if _, err := pinned("extractor", ""); err == nil {
		t.Error("a relative path was taken")
	}
}

func TestDocumentFollowsNoLink(t *testing.T) {
	directory := t.TempDir()
	write(t, filepath.Join(directory, "a/b/document"), []byte("{}"))
	if err := os.Symlink("a", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("document", filepath.Join(directory, "a/b/link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if data, err := document(root, "a/b/document", 2); err != nil || string(data) != "{}" {
		t.Fatalf("%q %v", data, err)
	}
	for _, name := range []string{"link/b/document", "a/b/link", "a/b", "a/b/none", "../document"} {
		if data, err := document(root, name, 2); err == nil {
			t.Errorf("%s = %q", name, data)
		}
	}
	if _, err := document(root, "a/b/document", 1); err == nil {
		t.Error("a document over its bound was read")
	}
}
