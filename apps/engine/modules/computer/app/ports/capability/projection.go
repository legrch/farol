package capability

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// ApprovalProjection narrows the current computer approval for one client.
// Project runs under the Store lock. It must be pure, quick and take no lock.
// A false result withholds approval for this read.
type ApprovalProjection interface {
	Project(authority.Approval) (*authority.Approval, bool)
}
