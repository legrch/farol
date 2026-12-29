package read

import (
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

func TestResetReservesTheLaneAndKeepsThePreview(t *testing.T) {
	for _, held := range []*preview{nil, {id: "preview"}, {id: "sent", given: true}} {
		s := &Service{parts: Dependencies{Gate: new(sync.Mutex)}, held: held}
		p := Previews{Owner: s}
		pending, release, err := p.Reserve()
		if err != nil || pending != (held != nil && !held.given) {
			t.Fatal(pending, err)
		}
		if _, err := s.take(); err != read.ErrBusy {
			t.Fatal(err)
		}
		release()
		if got, err := s.take(); err != nil || got != held {
			t.Fatal(got, err)
		}
		s.release(held)
	}
}
