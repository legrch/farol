package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// ApprovalDigest digests one published approval.
func (Digest) ApprovalDigest(a authority.Approval) (string, error) {
	return digested(a)
}
