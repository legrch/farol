// Package rootfixture is the approved workspace on disk that the tests of the
// filesystem client and of what lies below it share.
package rootfixture

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Descriptor is a new private directory, approved as it stands.
func Descriptor(t *testing.T) clientport.Descriptor {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	var info unix.Stat_t
	if err := unix.Lstat(root, &info); err != nil {
		t.Fatal(err)
	}
	return clientport.Descriptor{
		WorkspaceID: "fixture",
		Root:        root,
		ApprovedRoot: workspace.Root{
			Path:   root,
			Device: strconv.FormatUint(uint64(info.Dev), 10),
			Inode:  strconv.FormatUint(uint64(info.Ino), 10),
		},
	}
}

// Put writes one file of the workspace.
func Put(t *testing.T, d clientport.Descriptor, name string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.Root, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// Code requires a refusal of code that is never retried.
func Code(t *testing.T, err error, code string) {
	t.Helper()
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure.Code != code || failure.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
