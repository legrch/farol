package capability

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// Preview is the one read-only task that may still be sent, or was.
type Preview struct {
	ID      string
	Receipt peer.ReadReceipt
	Prompt  string
	// Approval is the one confirmation asked for, and what came of it.
	Approval *PreviewApproval
	// Kept: a withdrawal failed, so the intent may still be admitted.
	Kept bool
	// Given: the preview was given to its Send and is not withdrawn any more.
	Given bool
}

// PreviewApproval is one confirmation and what came of it.
type PreviewApproval struct {
	Principal string
	Seen      domainapproval.AccountObservation
	Err       error
}

// Previews holds the one preview for one command at a time.
type Previews interface {
	Take() (*Preview, error)
	Release(*Preview)
}
