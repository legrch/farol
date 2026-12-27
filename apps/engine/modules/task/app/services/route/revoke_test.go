package route

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestRevokeOnlyClears(t *testing.T) {
	s, w := open(t)
	got, err := s.Revoke(context.Background(), RevokeCommand{})
	if err != nil || got.Outcome != (Outcome{Status: Done}) || len(w.asked) != 1 || w.asked[0] != "clear" {
		t.Error(got, err, w.asked)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, _ := s.Revoke(ctx, RevokeCommand{}); got.Outcome != refused(codex.RouteUnavailable) || len(w.asked) != 1 {
		t.Error("cancelled: ", got, w.asked)
	}
}
