package capability

import (
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// Preview is the one read-only task that may still be sent, or was.
type Preview struct {
	ID      string
	Receipt peerport.ReadReceipt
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
	Seen      approval.AccountObservation
	Err       error
}

// Previews holds the one preview for one command at a time.
type Previews interface {
	// A successful call reserves the slot even when it contains no preview.
	// The caller must release the slot in both cases.
	FindAndHold() (*Preview, error)
	Release(*Preview)
}
