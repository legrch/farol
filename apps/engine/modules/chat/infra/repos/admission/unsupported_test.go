//go:build !darwin && !linux

package admission

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestOtherSystemsAdmitNothing(t *testing.T) {
	store := &Repository{system: native()}
	key := strings.Repeat("a", 64)
	if store.Admit(context.Background(), key, key) != repo.TurnUnavailable || store.Release(context.Background(), key) != repo.ReleaseUnavailable {
		t.Fatal("answered")
	}
}
