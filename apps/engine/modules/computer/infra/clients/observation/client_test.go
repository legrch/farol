package observation

import (
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestObserveOpensOverTheSealsWorkspace(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Stat(root, &stat); err != nil {
		t.Fatal(err)
	}
	seal := process.Seal{
		WorkspaceID: "work",
		Root:        root,
		RootIdentity: authority.RootIdentity{
			Device: strconv.FormatUint(uint64(stat.Dev), 10),
			Inode:  strconv.FormatUint(stat.Ino, 10),
		},
	}
	opened, err := New().Observe(seal)
	if err != nil {
		t.Fatal(err)
	}
	got, err := opened.ObserveWorkspace(t.Context())
	if err != nil || got.WorkspaceID != seal.WorkspaceID || got.Root != seal.Root || got.RootIdentity != seal.RootIdentity {
		t.Fatal(got, err)
	}
	seal.Root = ""
	var refused *domain.NativeFailure
	if _, err := New().Observe(seal); !errors.As(err, &refused) {
		t.Fatal("observer lost the refusal", err)
	}
}
