package capability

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
	ItemID, Text string
}

// ResponseSnapshot is the whole response as one lifecycle event reports it. Its
// output is the message when present.
type ResponseSnapshot struct {
	ID, Model, Status string
	Message           *ResponseMessage
	// ErrorCode is reported by response.failed only.
	ErrorCode string
}

// ResponseMessage is the assistant message item. An empty Text is no content.
type ResponseMessage struct{ ID, Status, Text string }
