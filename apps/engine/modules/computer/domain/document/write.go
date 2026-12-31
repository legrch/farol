package document

// Written is what became of a conditional write of the document.
type Written uint8

const (
	Committed  Written = iota + 1
	NotWritten         // Proven refusal before the write; nothing can have been written.
	Unknown
)
