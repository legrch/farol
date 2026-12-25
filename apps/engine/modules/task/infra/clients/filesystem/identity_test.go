//go:build unix

package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestIdentifyReadsOneUnchangedFile(t *testing.T) {
	_, file := scratch(t)
	var files Executables
	first, second := files.Identify(context.Background(), file), files.Identify(context.Background(), file)
	sum := sha256.Sum256([]byte("bytes"))
	if first.Refusal != "" || first != second || first.Identity.Digest != hex.EncodeToString(sum[:]) ||
		first.Identity.Size != 5 || first.Identity.Inode == 0 {
		t.Fatal(first, second)
	}
}

func TestIdentifyTellsAReplacedFileApart(t *testing.T) {
	root, file := scratch(t)
	var files Executables
	before := files.Identify(context.Background(), file)
	other := filepath.Join(root, "other")
	if err := os.WriteFile(other, []byte("bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, file); err != nil {
		t.Fatal(err)
	}
	after := files.Identify(context.Background(), file)
	if after.Identity.Digest != before.Identity.Digest || after.Identity == before.Identity {
		t.Fatal("same bytes under another file passed as the same file", before, after)
	}
}

func TestIdentifyRefusesWhatItCannotProve(t *testing.T) {
	root, file := scratch(t)
	path := func(name string) string { return filepath.Join(root, name) }
	write := func(name, body string, mode os.FileMode) string {
		if err := os.WriteFile(path(name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		// The umask must not soften the mode under test.
		if err := os.Chmod(path(name), mode); err != nil {
			t.Fatal(err)
		}
		return path(name)
	}
	if err := os.Symlink(file, path("link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path("pipe"), 0o700); err != nil {
		t.Fatal(err)
	}
	large := write("large", "x", 0o700)
	if err := os.Truncate(large, codex.MaximumBytes+1); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx      context.Context
		path     string
		want     codex.Refusal
		measured bool
	}{
		"missing":        {context.Background(), path("missing"), codex.Unreadable, false},
		"link":           {context.Background(), path("link"), codex.Unreadable, false},
		"directory":      {context.Background(), root, codex.NotRegular, false},
		"pipe":           {context.Background(), path("pipe"), codex.NotRegular, false},
		"group writable": {context.Background(), write("group", "x", 0o720), codex.Writable, true},
		"world writable": {context.Background(), write("world", "x", 0o702), codex.Writable, true},
		"empty":          {context.Background(), write("empty", "", 0o700), codex.Oversize, true},
		"too large":      {context.Background(), large, codex.Oversize, true},
		"cancelled":      {cancelled, file, codex.Unreadable, false},
	} {
		got := Executables{}.Identify(tc.ctx, tc.path)
		if got.Refusal != tc.want || got.Measured != tc.measured || got.Identity.Digest != "" {
			t.Error(name, got)
		}
	}
}
