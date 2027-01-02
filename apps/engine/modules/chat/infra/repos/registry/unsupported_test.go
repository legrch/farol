//go:build !darwin && !linux

package registry

import (
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestOtherSystemsAreUnavailable(t *testing.T) {
	if _, err := openFolder(t.TempDir()); !errors.Is(err, repoport.ErrRegistryUnavailable) {
		t.Fatal(err)
	}
}
