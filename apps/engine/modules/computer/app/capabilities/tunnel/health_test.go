package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestHealthIsReadOfAnOwnerAlone(t *testing.T) {
	s := serve(t)
	s.owner.health = &tunnel.Health{RuntimeGeneration: "run"}
	if s.Health(t.Context()) != nil {
		t.Fatal("a read without an owner")
	}
	s.owned()
	if s.Health(t.Context()) != s.owner.health {
		t.Fatal("not the owner's read")
	}
}
