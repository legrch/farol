package task

import (
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestFinishHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	page := &conversation.Shown{Routed: true}
	cmd := FinishTaskCommand{
		ID:         "id",
		State:      operation.Completed,
		Code:       "code",
		Deltas:     1,
		Characters: 2,
		Page:       page,
	}
	got, err := s.FinishTask(ctx, cmd)
	want := capabilityport.PreparedEnd{
		ID:         "id",
		State:      operation.Completed,
		Code:       "code",
		Deltas:     1,
		Characters: 2,
		Page:       page,
	}
	if err != nil || *got != (FinishTaskResult{
		Removed:   true,
		SavedErr:  beside,
		Record:    operation.Record{ID: "id"},
		RecordErr: beside,
	}) || !slices.Equal(held.asked, []any{want}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.FinishTask(ctx, cmd); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
