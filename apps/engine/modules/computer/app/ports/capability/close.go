package capability

// OriginalClose names the close acknowledgement an original Stop relies on.
type OriginalClose struct {
	// ParentID is the ID of the original Stop, OperationID the one of its Close.
	ParentID          string
	OperationID       string
	ReceiptDigest     string
	BackendGeneration string
	RuntimeID         string
}
