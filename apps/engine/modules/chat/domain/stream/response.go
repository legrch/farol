package stream

import "github.com/legrch/farol/apps/engine/modules/chat/domain/output"

// ResponseEvent is one frame of the Responses stream a conversation serves.
// Type is the event name and selects which of the other values it carries.
type ResponseEvent struct {
	Type     string
	Sequence uint64
	// Response is carried by the response.* lifecycle events.
	Response *ResponseSnapshot
	// Message is the item of an output_item event.
	Message *ResponseMessage
	// ItemID names the item of a part or text event, and Text is that event's
	// part text, delta or final text.
	ItemID string
	Text   string
}

// ResponseSnapshot is the whole response as one lifecycle event reports it. Its
// output is the message when present.
type ResponseSnapshot struct {
	ID      string
	Model   string
	Status  string
	Message *ResponseMessage
	// ErrorCode is reported by response.failed only.
	ErrorCode string
}

// ResponseMessage is the assistant message item. An empty Text is no content.
type ResponseMessage struct {
	ID     string
	Status string
	Text   string
}

// Responses publishes the answer of one turn into its buffer as Responses
// frames. No provider usage or tool execution is inferred.
type Responses struct {
	OperationID string
	Model       string
	Buffer      *Buffer
	// Frame writes the bytes of one event.
	Frame func(ResponseEvent) ([]byte, error)
}

// Created opens the response.
func (r Responses) Created(state output.State) error {
	response := r.snapshot(state, "in_progress")
	return r.append(Phase, ResponseEvent{
		Type:     "response.created",
		Response: &response,
	})
}

// Delta publishes one piece of text. The first one, while published names no
// reply yet, also opens the message and its part.
func (r Responses) Delta(published, state output.State, delta string) error {
	if published.ReplyID() == "" {
		item := message(state, "in_progress")
		item.Text = ""
		if err := r.append(Phase, ResponseEvent{
			Type:    "response.output_item.added",
			Message: &item,
		}); err != nil {
			return err
		}
		if err := r.append(Phase, ResponseEvent{
			Type:   "response.content_part.added",
			ItemID: item.ID,
		}); err != nil {
			return err
		}
	}
	return r.append(Delta, ResponseEvent{
		Type:   "response.output_text.delta",
		ItemID: state.ReplyID(),
		Text:   delta,
	})
}

// Completed closes the text, the message and the response.
func (r Responses) Completed(state output.State) error {
	if err := r.text(state); err != nil {
		return err
	}
	response := r.snapshot(state, "completed")
	return r.append(Terminal, ResponseEvent{
		Type:     "response.completed",
		Response: &response,
	})
}

// Failed ends the response with code. A message already opened stays incomplete.
func (r Responses) Failed(state output.State, code string) error {
	response := r.snapshot(state, "failed")
	response.ErrorCode = code
	return r.append(Terminal, ResponseEvent{
		Type:     "response.failed",
		Response: &response,
	})
}

func (r Responses) text(state output.State) error {
	id, text := state.ReplyID(), state.Text()
	if err := r.append(Phase, ResponseEvent{
		Type:   "response.output_text.done",
		ItemID: id,
		Text:   text,
	}); err != nil {
		return err
	}
	if err := r.append(Phase, ResponseEvent{
		Type:   "response.content_part.done",
		ItemID: id,
		Text:   text,
	}); err != nil {
		return err
	}
	item := message(state, "completed")
	return r.append(Phase, ResponseEvent{
		Type:    "response.output_item.done",
		Message: &item,
	})
}

// append numbers event after the last frame of the buffer.
func (r Responses) append(kind Kind, event ResponseEvent) error {
	event.Sequence = r.Buffer.Snapshot().LastSequence + 1
	bytes, err := r.Frame(event)
	if err != nil {
		return err
	}
	_, err = r.Buffer.Append(kind, bytes)
	return err
}

func (r Responses) snapshot(state output.State, status string) ResponseSnapshot {
	response := ResponseSnapshot{
		ID:     "resp-" + r.OperationID,
		Model:  r.Model,
		Status: status,
	}
	if state.ReplyID() != "" {
		itemStatus := status
		if status == "failed" {
			itemStatus = "incomplete"
		}
		item := message(state, itemStatus)
		response.Message = &item
	}
	return response
}

func message(state output.State, status string) ResponseMessage {
	return ResponseMessage{
		ID:     state.ReplyID(),
		Status: status,
		Text:   state.Text(),
	}
}
