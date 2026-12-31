package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestPollingIsReadOfAnOwnerAlone(t *testing.T) {
	s := serve(t)
	s.owner.polled = &tunnel.Polling{RuntimeGeneration: "run"}
	if s.Polling(t.Context()) != nil {
		t.Fatal("a read without an owner")
	}
	s.owned()
	if s.Polling(t.Context()) != s.owner.polled {
		t.Fatal("not the owner's read")
	}
}
