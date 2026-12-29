//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestAMemberDoesNotLeaveUnderItsOwnCalls(t *testing.T) {
	for _, class := range []Class{Working, Recording, Changing, Searching, Settling} {
		m := joined(t)
		_, err := m.Serve(ctx, ServeCommand{Class: class, Run: func(context.Context, Under) {
			if err := depart(m.Connection); !errors.Is(err, domain.ErrBusy) {
				t.Error(class, err)
			}
		}})
		if err := errors.Join(err, depart(m.Connection)); err != nil {
			t.Fatal(class, err)
		}
	}
}
