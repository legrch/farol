package digest

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// ApprovalDigest digests one published approval.
func (Client) ApprovalDigest(a authority.Approval) (string, error) {
	return digested(a)
}
