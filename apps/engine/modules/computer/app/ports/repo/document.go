package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Documents is the file of the owner's settings document.
type Documents interface {
	// LoadDocument answers nil with no error where no document is saved.
	LoadDocument() (*document.Object, error)
	// SaveDocument replaces the document. attempted says the replacement was submitted,
	// so that a failure may have left either document.
	SaveDocument(SaveDocumentParams) (attempted bool, err error)
	// ReplaceDocument replaces exactly expected with next, one revision later.
	ReplaceDocument(ReplaceDocumentParams) DocumentWrite
	// FenceDocument refuses every later write.
	FenceDocument()
	// CheckRoom fails while the volume takes no write as large as a publication.
	// It changes neither the document nor anything published.
	CheckRoom() error
}

type SaveDocumentParams struct {
	Document *document.Object
	Fence    DocumentFence
}

type ReplaceDocumentParams struct {
	Expected *document.Object
	Next     *document.Object
	Fence    DocumentFence
}

// DocumentHistory is the durable sign, outside the document, that this profile
// was set up: a document that is missing then was lost, not never written.
type DocumentHistory interface {
	// HasApproval is true once an approval was ever held, a withdrawn one too.
	HasApproval(context.Context) (bool, error)
}

// DocumentFence is the last checks of one write. Each may refuse it, and the
// file is then untouched.
type DocumentFence struct {
	// BeforeWrite is asked once the new bytes are durable beside the file.
	BeforeWrite func() error
	// BeforePublication is asked immediately before the replacement.
	BeforePublication func() error
}

// DocumentWrite is the answer of a conditional write; Document is the exact
// readback of a committed one.
type DocumentWrite struct {
	Written  document.Written
	Document *document.Object
}
