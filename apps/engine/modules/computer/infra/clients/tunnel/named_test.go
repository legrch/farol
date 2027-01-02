//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// What the owner names may be an alias; what is run is the file itself.
func TestNamedIsTheFileBehindThePathAndItsDigest(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file, alias := filepath.Join(directory, "tunnel-client"), filepath.Join(directory, "alias")
	must(t, os.WriteFile(file, []byte("client"), 0o755))
	must(t, os.Symlink(file, alias))
	for _, path := range []string{file, alias} {
		named, err := Programs{}.Named(path)
		if err != nil || *named != (tunnel.Executable{
			Path:   file,
			SHA256: digestOf(t, file),
		}) {
			t.Error(path, named, err)
		}
		must(t, (&Client{}).Verify(context.Background(), *named))
	}
	for path, want := range map[string]error{
		"tunnel-client":                    errSelectionInvalid,
		file + "\x00":                      errSelectionInvalid,
		directory:                          errExecutableUnsafe,
		filepath.Join(directory, "absent"): errExecutableUnsafe,
	} {
		if named, err := (Programs{}).Named(path); named != nil || !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Errorf("%q: %v %v", path, named, err)
		}
	}
}
