package stream

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
)

func responses(t *testing.T, events *[]ResponseEvent, fault error) Responses {
	t.Helper()
	buffer, err := New(Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TurnID:            "turn",
		TurnGeneration:    1,
	}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return Responses{
		OperationID: "operation",
		Model:       "model",
		Buffer:      buffer,
		Frame: func(e ResponseEvent) ([]byte, error) {
			*events = append(*events, e)
			return []byte(e.Type), fault
		},
	}
}

func lines(events []ResponseEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = fmt.Sprintf("%d %s", e.Sequence, e.Type)
	}
	return out
}

func TestResponsesNumberOneAnswerFromOpeningToCompletion(t *testing.T) {
	var events []ResponseEvent
	r := responses(t, &events, nil)
	empty := output.New(64, "", "")
	accepted, _, err := empty.Accept("user")
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := accepted.Block("user", "reply", "one", "a")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := first.Block("user", "reply", "two", "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(r.Created(empty), r.Delta(accepted, first, "a"), r.Delta(first, second, "b"), r.Completed(second)); err != nil {
		t.Fatal(err)
	}
	want := []string{"1 response.created", "2 response.output_item.added", "3 response.content_part.added", "4 response.output_text.delta", "5 response.output_text.delta", "6 response.output_text.done", "7 response.content_part.done", "8 response.output_item.done", "9 response.completed"}
	if got := lines(events); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	last := events[len(events)-1].Response
	if last.ID != "resp-operation" || last.Model != "model" || last.Status != "completed" || *last.Message != (ResponseMessage{
		ID:     "reply",
		Status: "completed",
		Text:   "ab",
	}) {
		t.Fatalf("%+v %+v", last, last.Message)
	}
}

func TestResponsesFailureLeavesTheMessageIncompleteAndKeepsTheWriterError(t *testing.T) {
	var events []ResponseEvent
	state, _, err := output.New(64, "", "").Accept("user")
	if err != nil {
		t.Fatal(err)
	}
	state, _, err = state.Block("user", "reply", "one", "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := responses(t, &events, nil).Failed(state, "CODE"); err != nil {
		t.Fatal(err)
	}
	failed := events[0].Response
	if events[0].Type != "response.failed" || failed.Status != "failed" || failed.ErrorCode != "CODE" || failed.Message.Status != "incomplete" {
		t.Fatalf("%+v", failed)
	}
	refused := errors.New("writer")
	r := responses(t, &events, refused)
	if err := r.Failed(state, "CODE"); !errors.Is(err, refused) || r.Buffer.Snapshot().LastSequence != 0 {
		t.Fatal("a frame that was not written was published", err)
	}
}
