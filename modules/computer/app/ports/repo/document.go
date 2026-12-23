package repo

import "github.com/legrch/farol/modules/computer/domain/document"

// Documents is the file of the owner's settings document.
type Documents interface {
	// Load answers nil with no error where no document is saved.
	Load() (*document.Object, error)
	// Save replaces the document. attempted says the replacement was submitted,
	// so that a failure may have left either document.
	Save(*document.Object, DocumentFence) (attempted bool, err error)
	// SaveConditional replaces exactly expected with next, one revision later.
	SaveConditional(expected, next *document.Object, fence DocumentFence) DocumentWrite
	// Fence refuses every later write.
	Fence()
}

// DocumentFence is the last checks of one write. Each may refuse it, and the
// file is then untouched.
type DocumentFence struct {
	// BeforeWrite is asked once the new bytes are durable beside the file.
	BeforeWrite func() error
	// BeforePublication is asked immediately before the replacement.
	BeforePublication func() error
}

// DocumentPublication is what became of a conditional write.
type DocumentPublication uint8

const (
	DocumentCommitted DocumentPublication = iota + 1
	DocumentNotWritten
	DocumentUnknown
)

// DocumentWrite is the answer of a conditional write; Document is the exact
// readback of a committed one.
type DocumentWrite struct {
	Publication DocumentPublication
	Document    *document.Object
}
