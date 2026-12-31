package preview

import (
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestResetReservesTheLaneAndKeepsThePreview(t *testing.T) {
	for _, held := range []*capability.Preview{nil, {ID: "preview"}, {ID: "sent", Given: true}} {
		c := New(new(sync.Mutex))
		c.held = held
		if got, err := c.Take(); err != nil || got != held {
			t.Fatal(got, err)
		}
		if _, err := c.Take(); err != domain.ErrPreviewBusy {
			t.Fatal(err)
		}
		c.Release(held)
		if got, err := c.Take(); err != nil || got != held {
			t.Fatal(got, err)
		}
		c.Release(held)
	}
}
