package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// Incremental text is published as Responses frames. No provider usage or tool
// execution is inferred.
func appendModelFrame(h *Handle, buffer *stream.Buffer, kind stream.Kind, event capability.ResponseEvent) error {
	event.Sequence = buffer.Snapshot().LastSequence + 1
	bytes, err := h.owner.deps.Codec.Frame(event)
	if err != nil {
		return Invalid
	}
	_, err = buffer.Append(kind, bytes)
	return err
}
func responseValue(h *Handle, state output.State, status string) capability.ResponseSnapshot {
	response := capability.ResponseSnapshot{ID: "resp-" + h.fixed.OperationID, Model: h.target.Selection.Alias, Status: status}
	if state.ReplyID != "" {
		itemStatus := status
		if status == "failed" {
			itemStatus = "incomplete"
		}
		message := messageValue(state, itemStatus)
		response.Message = &message
	}
	return response
}
func messageValue(state output.State, status string) capability.ResponseMessage {
	return capability.ResponseMessage{ID: state.ReplyID, Status: status, Text: state.Text()}
}
func createdFrames(h *Handle, candidate *stream.Buffer) error {
	response := responseValue(h, h.output, "in_progress")
	return appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.created", Response: &response})
}
func deltaFrames(h *Handle, state output.State, delta string, candidate *stream.Buffer) error {
	if h.output.ReplyID == "" {
		item := messageValue(state, "in_progress")
		item.Text = ""
		if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.added", Message: &item}); err != nil {
			return err
		}
		if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.content_part.added", ItemID: item.ID}); err != nil {
			return err
		}
	}
	return appendModelFrame(h, candidate, stream.Delta, capability.ResponseEvent{Type: "response.output_text.delta", ItemID: state.ReplyID, Text: delta})
}
func completeFrames(h *Handle, state output.State, candidate *stream.Buffer) error {
	if err := completeTextFrames(h, state, candidate); err != nil {
		return err
	}
	response := responseValue(h, state, "completed")
	return appendModelFrame(h, candidate, stream.Terminal, capability.ResponseEvent{Type: "response.completed", Response: &response})
}
func completeTextFrames(h *Handle, state output.State, candidate *stream.Buffer) error {
	id, text := state.ReplyID, state.Text()
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_text.done", ItemID: id, Text: text}); err != nil {
		return err
	}
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.content_part.done", ItemID: id, Text: text}); err != nil {
		return err
	}
	item := messageValue(state, "completed")
	return appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.done", Message: &item})
}
func failureFrames(h *Handle, code string, candidate *stream.Buffer) error {
	response := responseValue(h, h.output, "failed")
	response.ErrorCode = code
	return appendModelFrame(h, candidate, stream.Terminal, capability.ResponseEvent{Type: "response.failed", Response: &response})
}
