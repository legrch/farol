package capability

// OriginalClose names the close acknowledgement an original Stop relies on.
type OriginalClose struct {
	// ParentID is the ID of the original Stop, OperationID the one of its Close.
	ParentID, OperationID, ReceiptDigest, BackendGeneration, RuntimeID string
}
