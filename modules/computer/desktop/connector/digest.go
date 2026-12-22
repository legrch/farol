package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Digest is the publication receipt's codec. ApprovalDigest is the
// receipt's approval digest: the hexadecimal SHA-256 of the approval's JSON
// encoding.
type Digest struct{}

// ApprovalDigest digests one published approval.
func (Digest) ApprovalDigest(a authority.Approval) (string, error) {
	digest, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(digest)
	return hex.EncodeToString(h[:]), nil
}
