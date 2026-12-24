package task

import "github.com/legrch/farol/apps/engine/kernel/domain/failure"

// Why a task is not prepared or not sent. The codes are the desktop app's own
// words, and none of these has written or sent anything.
var (
	ErrSettings     = failure.New(failure.Refused, "SETTINGS_UNAVAILABLE")
	ErrReview       = failure.New(failure.Refused, "CHATGPT_TASK_REQUIRES_REVIEW")
	ErrAccount      = failure.New(failure.Refused, "CHATGPT_CONNECTION_NOT_VERIFIED")
	ErrWorkspace    = failure.New(failure.Refused, "WORKSPACE_NOT_FOUND")
	ErrUnidentified = failure.New(failure.Refused, "WORKSPACE_VERIFICATION_REQUIRED")

	// A preview of the other kind, or of this one, is already held.
	ErrReadPending       = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_PENDING")
	ErrAttachmentPending = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_PENDING")

	ErrReadAbsent        = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_NOT_FOUND")
	ErrAttachmentAbsent  = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND")
	ErrReadExpired       = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_EXPIRED")
	ErrAttachmentExpired = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED")

	// The selected files and their private copies. No message names a file.
	ErrType      = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED")
	ErrSize      = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_TOO_LARGE")
	ErrMissing   = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_REFERENCE_MISSING")
	ErrSelection = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_SELECTION_INVALID")
	ErrStaging   = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_STAGING_FAILED")
	// ErrLeftover is told in the same words; it says that a copy could not be
	// taken back and may still be on disk.
	ErrLeftover = failure.New(failure.Refused, ErrStaging.Code())
)
