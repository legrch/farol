package handoff

import (
	"context"
	"strings"
	"testing"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func (o *ownerScript) ReleaseHandoff(_ context.Context, c ownersvc.ReleaseHandoffCommand) (*ownersvc.ReleaseHandoffResult, error) {
	o.called++
	o.release = c.Target
	return &ownersvc.ReleaseHandoffResult{ReleasedAt: millis("2026-12-30T12:00:00Z")}, o.err
}

func TestReleaseEchoesExactlyTheRowAndReturnsTheRecordedTime(t *testing.T) {
	o := &ownerScript{}
	target := wire.TaskHandoffRelease{
		TaskId:      id24,
		OperationId: "op",
		Binding:     strings.Repeat("a", 64),
		Revision:    "7",
	}
	if out := callOwner(t, o, "task.owner.release", "other", target); out.Status != "refused" || o.called != 0 {
		t.Fatal(out)
	}
	answers(t, callOwner(t, o, "task.owner.release", "op", target), "ok", `{"releasedAt":"2026-12-30T12:00:00.000Z"}`)
	if o.called != 1 || o.release != (task.Release{
		TaskID:      id24,
		OperationID: "op",
		Binding:     target.Binding,
		Revision:    7,
	}) {
		t.Fatal(o)
	}
}
