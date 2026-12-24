//go:build !darwin && !linux

package registry

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

func TestOtherSystemsAreUnavailable(t *testing.T) {
	if _, err := openFolder(t.TempDir()); !errors.Is(err, repo.ErrRegistryUnavailable) {
		t.Fatal(err)
	}
}
