package lifecycle

import (
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/domain/output"
	"github.com/legrch/farol/modules/chat/domain/stream"
)

// Incremental text and one explicitly selected external caller-tool round use
// the existing Responses route. No provider usage or tool execution is inferred.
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
		if h.caller == nil || !h.caller.roundOpened || len(state.Text()) > h.caller.textOffset {
			message := modelMessageValue(h, state, itemStatus)
			response.Message = &message
		}
	}
	if h.caller != nil {
		response.Model = h.caller.request.Scope.Model
		if h.caller.roundOpened {
			response.ID += "-1"
		}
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
	if h.caller != nil && h.caller.phase != callerReturned {
		return Unsettled
	}
	if h.output.ReplyID == "" || (h.caller != nil && h.caller.roundOpened && len(h.output.Text()) == h.caller.textOffset) {
		item := modelMessageValue(h, state, "in_progress")
		item.Text = ""
		if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.added", Message: &item}); err != nil {
			return err
		}
		if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.content_part.added", ItemID: item.ID}); err != nil {
			return err
		}
	}
	return appendModelFrame(h, candidate, stream.Delta, capability.ResponseEvent{Type: "response.output_text.delta", ItemID: modelMessageID(h, state), Text: delta})
}
func completeFrames(h *Handle, state output.State, candidate *stream.Buffer) error {
	if h.caller != nil && (h.caller.phase != callerReturned || len(state.Text()) <= h.caller.textOffset) {
		return Unsettled
	}
	if err := completeTextFrames(h, state, candidate); err != nil {
		return err
	}
	response := responseValue(h, state, "completed")
	return appendModelFrame(h, candidate, stream.Terminal, capability.ResponseEvent{Type: "response.completed", Response: &response})
}
func completeTextFrames(h *Handle, state output.State, candidate *stream.Buffer) error {
	id, text := modelMessageID(h, state), modelText(h, state)
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_text.done", ItemID: id, Text: text}); err != nil {
		return err
	}
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.content_part.done", ItemID: id, Text: text}); err != nil {
		return err
	}
	item := modelMessageValue(h, state, "completed")
	return appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.done", Message: &item})
}
func failureFrames(h *Handle, code string, candidate *stream.Buffer) error {
	response := responseValue(h, h.output, "failed")
	response.ErrorCode = code
	return appendModelFrame(h, candidate, stream.Terminal, capability.ResponseEvent{Type: "response.failed", Response: &response})
}

func modelMessageID(h *Handle, state output.State) string {
	if h.caller != nil && h.caller.roundOpened {
		return state.ReplyID + "-round-1"
	}
	return state.ReplyID
}
func modelText(h *Handle, state output.State) string {
	if h.caller != nil && h.caller.roundOpened {
		return state.Text()[h.caller.textOffset:]
	}
	return state.Text()
}
func modelMessageValue(h *Handle, state output.State, status string) capability.ResponseMessage {
	return capability.ResponseMessage{ID: modelMessageID(h, state), Status: status, Text: modelText(h, state)}
}
func callerToolFrames(h *Handle, call *CallerToolCall, candidate *stream.Buffer) error {
	if err := completeTextFrames(h, h.output, candidate); err != nil {
		return err
	}
	c := call.request.Call
	opening := capability.ResponseCall{ItemID: c.ItemID, CallID: c.CallID, Name: c.Name, Namespace: c.Namespace}
	added := opening
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.added", Call: &added}); err != nil {
		return err
	}
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.function_call_arguments.delta", ItemID: c.ItemID, Text: c.Arguments}); err != nil {
		return err
	}
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.function_call_arguments.done", ItemID: c.ItemID, Text: c.Arguments}); err != nil {
		return err
	}
	opening.Arguments, opening.Completed = c.Arguments, true
	if err := appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.output_item.done", Call: &opening}); err != nil {
		return err
	}
	response := responseValue(h, h.output, "completed")
	message := messageValue(h.output, "completed")
	response.Model, response.Message, response.Call = call.request.Scope.Model, &message, &opening
	// HTTP round completion deliberately does not close the Chat stream/turn.
	return appendModelFrame(h, candidate, stream.Phase, capability.ResponseEvent{Type: "response.completed", Response: &response})
}
