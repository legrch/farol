//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestAMemberDoesNotLeaveUnderItsOwnCalls(t *testing.T) {
	for _, class := range []Class{working, Recording, Searching, Settling} {
		m := joined(t)
		err := m.Serve(ctx, class, false, func(context.Context, Under) {
			if err := depart(m.Service); !errors.Is(err, domain.ErrBusy) {
				t.Error(class, err)
			}
		})
		if err := errors.Join(err, depart(m.Service)); err != nil {
			t.Fatal(class, err)
		}
	}
}
