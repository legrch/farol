package wire

import "github.com/legrch/farol/apps/engine/kernel/domain/digest"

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
	return r.Binding.Valid() && r.Execution.Valid() && digest.Valid(r.ChallengeSHA256) && ValidID(r.WorkspaceID) && digest.Valid(r.CallIDSHA256)
}

// Valid reports a receipt within its limits.
func (r CatalogueReceipt) Valid() bool {
	return r.Binding.Valid() && r.Execution.Valid() && digest.Valid(r.ChallengeSHA256) && digest.Valid(r.CallIDSHA256)
}

// Valid reports a state that may be disclosed: one that has at most one receipt,
// of the disclosed slot, and the digest exactly where it has one.
func (s VerificationState) Valid() bool {
	if !s.Binding.Valid() || s.CheckID != nil && !ValidID(*s.CheckID) {
		return false
	}
	switch {
	case s.Receipt != nil:
		return s.CatalogueReceipt == nil && s.Receipt.Valid() && s.Receipt.Binding == s.Binding && s.digested()
	case s.CatalogueReceipt != nil:
		return s.CatalogueReceipt.Valid() && s.CatalogueReceipt.Binding == s.Binding && s.digested()
	}
	return s.ReceiptSHA256 == nil
}

func (s VerificationState) digested() bool {
	return s.ReceiptSHA256 != nil && digest.Valid(*s.ReceiptSHA256)
}
