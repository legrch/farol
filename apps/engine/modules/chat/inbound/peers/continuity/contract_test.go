package continuity

import (
	"context"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
)

type recovery struct {
	fence *app.RecoverResult
}

func (r *recovery) Concluded(app.ConcludedQuery) app.ConcludedResult {
	return app.ConcludedResult{Fence: r.fence}
}

func TestTheConclusionIsToldOnceThereIsOne(t *testing.T) {
	owner := &recovery{}
	c := New(owner)
	got, err := c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{}) {
		t.Fatal(got, err)
	}
	owner.fence = &app.RecoverResult{Status: app.FenceKept, Code: "C", Held: true}
	got, err = c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{Concluded: true, Status: "kept", Code: "C", Held: true}) {
		t.Fatal(got, err)
	}
}
