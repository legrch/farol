//go:build darwin || linux

package filesystem

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func imageFixtureRoot(t *testing.T, path string) workspace.Root {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	v := info.Sys().(*syscall.Stat_t)
	return workspace.Root{
		Path:   path,
		Device: strconv.FormatUint(uint64(v.Dev), 10),
		Inode:  strconv.FormatUint(uint64(v.Ino), 10),
	}
}

func TestComputerImageRootBindsKernelExecutable(t *testing.T) {
	root, err := ImageRoot()
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	expected := imageFixtureRoot(t, filepath.Dir(executable))
	if root != expected {
		t.Fatalf("image root not bound to actual executable: %+v", root)
	}
}

func TestImageDirectoryCoversTheWholeBundleOfAPackagedBackend(t *testing.T) {
	for executable, want := range map[string]string{
		"/Applications/Farol.app/Contents/Resources/app/farol-backend": "/Applications/Farol.app",
		"/Applications/Farol.app/Contents/Resources/app/other":         "/Applications/Farol.app/Contents/Resources/app",
		"/Applications/Farol.app/Contents/Resources/bin/farol-backend": "/Applications/Farol.app/Contents/Resources/bin",
		"/Applications/Farol.app/Contents/Other/app/farol-backend":     "/Applications/Farol.app/Contents/Other/app",
		"/Applications/Farol.app/Other/Resources/app/farol-backend":    "/Applications/Farol.app/Other/Resources/app",
		"/work/dev-core/farol-backend":                                 "/work/dev-core",
	} {
		if got := imageDirectory(executable); got != want {
			t.Fatal(executable, got)
		}
	}
}

func TestProtectedRootCarriesDecimalIdentity(t *testing.T) {
	want := workspace.Root{
		Path:   "/state",
		Device: "18446744073709551615",
		Inode:  "9007199254740993",
	}
	if got := ProtectedRoot("/state", 18446744073709551615, 9007199254740993); got != want {
		t.Fatal(got)
	}
}
