package preview

import (
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestReleaseKeepsThePreviewItIsGivenAndNoneForNil(t *testing.T) {
	c := New(new(sync.Mutex))
	for _, left := range []*capabilityport.Preview{{ID: "preview"}, nil} {
		if _, err := c.FindAndHold(); err != nil {
			t.Fatal(err)
		}
		c.Release(left)
		got, err := c.FindAndHold()
		if err != nil || got != left {
			t.Fatal(got, err)
		}
		c.Release(got)
	}
}
