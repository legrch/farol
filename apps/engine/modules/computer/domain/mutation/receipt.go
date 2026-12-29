package mutation

import (
	"crypto/sha256"
	"encoding/hex"
)

// Matches checks the preimage and result while the requested content is still available.
func (r Receipt) Matches(op Operation) bool {
	return ValidNativeReceipt(r, op) && preimageMatches(op, r.BeforeSHA256) && resultMatches(op, r)
}

func preimageMatches(op Operation, observed *string) bool {
	switch v := op.(type) {
	case Scratch:
		return observed == nil
	case Write:
		return v.ExpectedSHA256 == nil && observed == nil || v.ExpectedSHA256 != nil && observed != nil && *v.ExpectedSHA256 == *observed
	case Edit:
		return observed != nil && v.ExpectedSHA256 == *observed
	case Remove:
		return observed != nil && v.ExpectedSHA256 == *observed
	}
	return false
}

// resultMatches says whether the receipt tells of the file that the operation asked
// for: a later read has the receipt alone and cannot tell. What an edit left is known
// to the native side only, except how many texts it replaced.
func resultMatches(op Operation, receipt Receipt) bool {
	switch v := op.(type) {
	case Write:
		sum := sha256.Sum256([]byte(v.Content))
		return receipt.Bytes == uint64(len(v.Content)) && receipt.AfterSHA256 == hex.EncodeToString(sum[:])
	case Edit:
		return receipt.Replacements == uint32(len(v.Edits))
	}
	return true
}
