package connection

import "context"

// codeRepeated answers an operation ID already spent: what that operation did is
// not known here.
const codeRepeated = "computer_connection_repeated"

// ended answers a call that ended before the owner was asked. A command's
// operation ID is spent by then, so what became of it is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
