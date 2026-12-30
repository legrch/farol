package publication

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

var _ capability.CurrentOwnerApproval = (*lease)(nil)
