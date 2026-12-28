package connector

// VerificationReceipt is the answered challenge of one slot over one workspace.
// It names no file: the challenge and the call are digests.
type VerificationReceipt struct {
	Binding         Binding
	Execution       Execution
	ChallengeSHA256 string
	WorkspaceID     string
	CallIDSHA256    string
	EntryCount      uint32
	Truncated       bool
}

// CatalogueReceipt is the answered challenge of one slot whose approval has no
// workspace. It proves no file access.
type CatalogueReceipt struct {
	Binding         Binding
	Execution       Execution
	ChallengeSHA256 string
	CallIDSHA256    string
	WorkspaceCount  uint32
}

// VerificationState is what one slot discloses of its verification: at most one
// receipt with the digest of its bytes. CheckID is the status check that an
// observation echoes, and never an earlier one.
type VerificationState struct {
	Binding          Binding
	CheckID          *string
	Receipt          *VerificationReceipt
	CatalogueReceipt *CatalogueReceipt
	ReceiptSHA256    *string
}

// Valid reports a receipt within its limits.
func (r VerificationReceipt) Valid() bool {
	return r.Binding.Valid() && r.Execution.Valid() && ValidDigest(r.ChallengeSHA256) && ValidID(r.WorkspaceID) && ValidDigest(r.CallIDSHA256)
}

// Valid reports a receipt within its limits.
func (r CatalogueReceipt) Valid() bool {
	return r.Binding.Valid() && r.Execution.Valid() && ValidDigest(r.ChallengeSHA256) && ValidDigest(r.CallIDSHA256)
}

// Valid reports a state that may be disclosed.
func (s VerificationState) Valid() bool {
	return s.Binding.Valid() && (s.CheckID == nil || ValidID(*s.CheckID)) &&
		(s.Receipt == nil || s.Receipt.Valid()) && (s.CatalogueReceipt == nil || s.CatalogueReceipt.Valid()) &&
		(s.ReceiptSHA256 == nil || ValidDigest(*s.ReceiptSHA256))
}
