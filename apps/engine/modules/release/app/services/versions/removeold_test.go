package versions

import (
	"context"
	"errors"
	"testing"
)

type kept struct {
	calls   int
	failure error
}

func (k *kept) RemoveOld(context.Context) error {
	k.calls++
	return k.failure
}

func TestRemoveOldAsksTheRepoOnceAndReturnsItsError(t *testing.T) {
	repo := &kept{failure: errors.New("refused")}
	err := New(Deps{Versions: repo}).RemoveOld(context.Background())
	if err != repo.failure || repo.calls != 1 {
		t.Fatal(err, repo.calls)
	}
}
