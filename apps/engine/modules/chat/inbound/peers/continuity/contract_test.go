package continuity

import (
	"context"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/continuity"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

type recovery struct {
	fence *session.Fence
}

func (r *recovery) Concluded(context.Context, app.ConcludedQuery) (*app.ConcludedResult, error) {
	return &app.ConcludedResult{Fence: r.fence}, nil
}

func TestTheConclusionIsToldOnceThereIsOne(t *testing.T) {
	owner := &recovery{}
	c := New(owner)
	got, err := c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{}) {
		t.Fatal(got, err)
	}
	owner.fence = &session.Fence{Status: "kept", Code: "C", Held: true}
	got, err = c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{Concluded: true, Status: "kept", Code: "C", Held: true}) {
		t.Fatal(got, err)
	}
}
