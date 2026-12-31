//go:build unix

package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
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
