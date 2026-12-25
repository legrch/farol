//go:build !darwin && !linux

package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestOtherSystemsHaveNoLedger(t *testing.T) {
	r, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := r.Load(context.Background(), operation.Journal{}); found || !errors.Is(err, repo.ErrOperationUnreadable) {
		t.Fatal(found, err)
	}
}
