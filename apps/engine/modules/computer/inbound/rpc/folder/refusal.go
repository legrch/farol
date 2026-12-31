package folder

import "context"

// codeRepeated answers an operation ID already spent, as the document's own
// effects do. It is no answer about what that operation did: the desktop reads
// it as unknown.
const codeRepeated = "settings_document_repeated"

// ended answers a call that ended before the owner was asked. An effect's
// operation ID is spent by then, so what became of it is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
