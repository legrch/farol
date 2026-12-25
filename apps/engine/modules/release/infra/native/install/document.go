package install

import (
	"os"
	"path/filepath"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

// ReadManifest reads a regular manifest file of at most 64 KiB.
func (Files) ReadManifest(path string) ([]byte, error) {
	s, err := os.Lstat(path)
	if err != nil || !s.Mode().IsRegular() || s.Size() > 65536 {
		return nil, installdomain.New(installdomain.ManifestInvalid)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, installdomain.New(installdomain.ManifestInvalid)
	}
	return b, nil
}

// StagedBuild reads the staged bundle's build identity only when it is a
// regular file of at most 64 KiB that stayed the same file and size.
func (Files) StagedBuild(stage string) ([]byte, bool) {
	file := filepath.Join(stage, "Contents", "Resources", "app", "build-identity.json")
	before, err := os.Lstat(file)
	if err != nil || !before.Mode().IsRegular() || before.Size() > 65536 {
		return nil, false
	}
	data, err := os.ReadFile(file)
	after, afterErr := os.Lstat(file)
	if err != nil || afterErr != nil || !os.SameFile(before, after) || int64(len(data)) != before.Size() || after.Size() != before.Size() {
		return nil, false
	}
	return data, true
}
