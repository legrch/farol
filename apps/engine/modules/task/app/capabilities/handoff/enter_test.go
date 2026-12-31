package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestEnterTakesNoCallOnceTheEndBegan(t *testing.T) {
	s := served(controlling)
	held(t, s.Capability, true)()
	s.Settle(context.Background())
	if leave, err := s.Enter(false); leave != nil || err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
