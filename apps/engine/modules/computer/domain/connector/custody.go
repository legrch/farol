package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// RecordStatus is what became of one change of the connector record.
type RecordStatus uint8

const (
	// RecordDone: the document holds the change.
	RecordDone RecordStatus = iota + 1
	// RecordRefused: provably nothing was written.
	RecordRefused
	// RecordUnknown: the change may be saved. It is never retried.
	RecordUnknown
)

// Recorded answers one change, with the document as it then stands, nil where
// the settings cannot be shown.
type Recorded struct {
	Status   RecordStatus
	Code     string
	Document *document.Object
	// SourceChanged says a credential settlement found another durable document.
	SourceChanged bool
}
