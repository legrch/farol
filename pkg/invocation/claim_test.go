package invocation

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
)

// Every group of methods has its own set of spent operation IDs.
func TestOneSetOfSpentOperationsPerGroup(t *testing.T) {
	claim, other := Claims(), Claims()
	if claim("op") != nil || claim("op") == nil || other("op") != nil {
		t.Fatal("not once per set")
	}
}

func TestAClaimSetAdmitsAnIDOnce(t *testing.T) {
	claim := Claims()
	for _, row := range []struct {
		operation string
		want      error
	}{
		{"op", nil},
		{"op", fence.ErrReused},
		{"other", nil},
		{"", fence.ErrInvalid},
	} {
		if err := claim(row.operation); !errors.Is(err, row.want) {
			t.Error(row.operation, err)
		}
	}
	var admitted atomic.Int32
	var calls sync.WaitGroup
	for range 16 {
		calls.Go(func() {
			if claim("together") == nil {
				admitted.Add(1)
			}
		})
	}
	calls.Wait()
	if admitted.Load() != 1 {
		t.Fatal(admitted.Load())
	}
}
