package capability

// ResponseEvent is one frame of the Responses stream a conversation serves.
// Type is the event name and selects which of the other values it carries.
type ResponseEvent struct {
	Type     string
	Sequence uint64
	// Response is carried by the response.* lifecycle events.
	Response *ResponseSnapshot
	// Message and Call are the item of an output_item event.
	Message *ResponseMessage
	Call    *ResponseCall
	// ItemID names the item of a part, text or arguments event, and Text is
	// that event's part text, delta, final text or arguments.
	ItemID, Text string
}

// ResponseSnapshot is the whole response as one lifecycle event reports it. Its
// output is the message and then the call, each when present.
type ResponseSnapshot struct {
	ID, Model, Status string
	Message           *ResponseMessage
	Call              *ResponseCall
	// ErrorCode is reported by response.failed only.
	ErrorCode string
}

// ResponseMessage is the assistant message item. An empty Text is no content.
type ResponseMessage struct{ ID, Status, Text string }

// ResponseCall is the external function call item.
type ResponseCall struct {
	ItemID, CallID, Name string
	Namespace            *string
	Arguments            string
	Completed            bool
}
