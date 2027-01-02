package continuity

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

type recovery struct {
	fence *session.Fence
}

func (r *recovery) Concluded() (session.Fence, bool) {
	if r.fence == nil {
		return session.Fence{}, false
	}
	return *r.fence, true
}

func TestTheConclusionIsToldOnceThereIsOne(t *testing.T) {
	owner := &recovery{}
	c := New(owner)
	got, err := c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{}) {
		t.Fatal(got, err)
	}
	owner.fence = &session.Fence{
		Status: "kept",
		Code:   "C",
		Held:   true,
	}
	got, err = c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{
		Concluded: true,
		Status:    "kept",
		Code:      "C",
		Held:      true,
	}) {
		t.Fatal(got, err)
	}
}
