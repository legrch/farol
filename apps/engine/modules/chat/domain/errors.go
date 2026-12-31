// Package domain names what the rules of Chat refuse. A code a caller already sees
// keeps its spelling. The entities are in the packages below; none is imported here.
package domain

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// The refusals of the live tasks. Those without a code are named by the adapter that
// first answers with them.
var (
	ErrCapacity            = errors.New("TASK_CAPACITY_REACHED")
	ErrDuplicate           = errors.New("LIVE_TASK_IDENTITY_DUPLICATE")
	ErrOccupied            = errors.New("LIVE_TASK_REGISTRY_NOT_EMPTY")
	ErrConversationValue   = errors.New("live task value is not storable")
	ErrRevision            = errors.New("live task revision is exhausted")
	ErrConversationMissing = errors.New("TASK_NOT_FOUND")
	ErrIdle                = errors.New("TASK_NOT_RUNNING")
	ErrStale               = errors.New("live task admission was replaced")
)

// The refusals of a command that no change of the tasks makes. ErrConversationMissing
// is that of the changes themselves.
var (
	ErrOperationPending = errors.New("TASK_OPERATION_IN_PROGRESS")
	ErrFixtures         = errors.New("TASKS_UNAVAILABLE")
	ErrUnwritable       = errors.New("TASK_STATE_UNAVAILABLE")
	ErrUnverified       = errors.New("CHATGPT_CONNECTION_NOT_VERIFIED")
	ErrPageless         = errors.New("TASK_ROUTE_UNAVAILABLE")
)

// The refusals of the operation journal's rules. Each is decided before anything is
// written.
var (
	ErrOperationActive     = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_ACTIVE")
	ErrOperationConflict   = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_CONFLICT")
	ErrOperationTransition = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_TRANSITION")
	ErrOperationNotFound   = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_NOT_FOUND")
	// ErrOperationValue: a value that no record can hold. It has no code of its own.
	ErrOperationValue = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
)

// The refusals of asking about one selected file.
var (
	// ErrPromptTooLarge: the prompt does not fit one message.
	ErrPromptTooLarge = failure.New(failure.Refused, "CHATGPT_PROMPT_TOO_LARGE")
	// ErrPreviewBusy: another command of the same preview is under way.
	ErrPreviewBusy = failure.New(failure.Refused, "CHATGPT_TASK_IN_PROGRESS")
	// ErrPreviewPending: a preview is held that was neither sent nor discarded.
	ErrPreviewPending = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_PENDING")
	// ErrPreviewAbsent: no such preview is held.
	ErrPreviewAbsent = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_NOT_FOUND")
	// ErrPreviewExpired: the saved conversation is no longer the one of the preview.
	ErrPreviewExpired = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_EXPIRED")
	// ErrAccountUnconfirmed: the owner confirmed no account for the preview.
	ErrAccountUnconfirmed = failure.New(failure.Refused, "CHATGPT_ACCOUNT_CONFIRMATION_INVALID")
	// ErrConversationBusy: Chat was at work. Nothing was queued, and the same
	// preview may be sent later.
	ErrConversationBusy = failure.New(failure.Refused, "CHATGPT_CONVERSATION_BUSY")
	// ErrConversationRefused: the Send was refused before a turn was queued, and the
	// preview stands; or a discard was, because the preview was given to its Send.
	ErrConversationRefused = failure.New(failure.Refused, "CHATGPT_CONVERSATION_REFUSED")
	// ErrNotAdmitted: Computer admitted nothing.
	ErrNotAdmitted = failure.New(failure.Refused, "CHATGPT_TASK_REQUIRES_REVIEW")
	// ErrReadReview: a read intent may still be admitted.
	ErrReadReview = failure.New(failure.Unknown, "CHATGPT_TASK_REQUIRES_REVIEW")
	// ErrConversationUnconfirmed: the message may have been sent. It is never sent
	// again.
	ErrConversationUnconfirmed = failure.New(failure.Unknown, "CHATGPT_CONVERSATION_UNCONFIRMED")
)

// Why a task is not prepared or not sent. The codes are the desktop app's own
// words, and none of these has written or sent anything.
var (
	ErrSettings              = failure.New(failure.Refused, "SETTINGS_UNAVAILABLE")
	ErrTaskReview            = failure.New(failure.Refused, "CHATGPT_TASK_REQUIRES_REVIEW")
	ErrAccountUnverified     = failure.New(failure.Refused, "CHATGPT_CONNECTION_NOT_VERIFIED")
	ErrWorkspaceMissing      = failure.New(failure.Refused, "WORKSPACE_NOT_FOUND")
	ErrWorkspaceUnidentified = failure.New(failure.Refused, "WORKSPACE_VERIFICATION_REQUIRED")

	// A preview of the other kind, or of this one, is already held.
	ErrReadPending       = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_PENDING")
	ErrAttachmentPending = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_PENDING")

	ErrReadAbsent        = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_NOT_FOUND")
	ErrAttachmentAbsent  = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND")
	ErrReadExpired       = failure.New(failure.Refused, "CHATGPT_TASK_PREVIEW_EXPIRED")
	ErrAttachmentExpired = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED")

	// The selected files and their private copies. No message names a file.
	ErrAttachmentType      = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED")
	ErrAttachmentSize      = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_TOO_LARGE")
	ErrAttachmentMissing   = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_REFERENCE_MISSING")
	ErrAttachmentSelection = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_SELECTION_INVALID")
	ErrAttachmentStaging   = failure.New(failure.Refused, "CHATGPT_ATTACHMENT_STAGING_FAILED")
	// ErrAttachmentLeftover is told in the same words; it says that a copy could not
	// be taken back and may still be on disk.
	ErrAttachmentLeftover = failure.New(failure.Refused, ErrAttachmentStaging.Code())
)

// ApprovalCode is a refusal of the approval of an account; its text is the code itself.
type ApprovalCode string

func (c ApprovalCode) Error() string {
	return string(c)
}

const (
	ErrApprovalInvalid     ApprovalCode = "CHAT_ACCOUNT_APPROVAL_INVALID"
	ErrApprovalMismatch    ApprovalCode = "CHAT_ACCOUNT_APPROVAL_MISMATCH"
	ErrApprovalUnavailable ApprovalCode = "CHAT_ACCOUNT_APPROVAL_UNAVAILABLE"
	ErrApprovalStale       ApprovalCode = "CHAT_ACCOUNT_APPROVAL_STALE"
	ErrApprovalCancelled   ApprovalCode = "CHAT_ACCOUNT_APPROVAL_CANCELLED"
	ErrApprovalCapacity    ApprovalCode = "CHAT_ACCOUNT_APPROVAL_CAPACITY"
)

// ObserveCode is a refusal of what the page shows of a turn; its text is the code itself.
type ObserveCode string

func (c ObserveCode) Error() string {
	return string(c)
}

const (
	ErrObserveInvalid     ObserveCode = "CHAT_OBSERVE_INVALID"
	ErrObserveCorrelation ObserveCode = "CHAT_OBSERVE_CORRELATION"
	ErrObserveSequence    ObserveCode = "CHAT_OBSERVE_SEQUENCE"
	ErrObserveGap         ObserveCode = "CHAT_OBSERVE_GAP"
)

// HandoffCode is a refusal of Chat's handoff; its text is the code itself.
type HandoffCode string

func (c HandoffCode) Error() string {
	return string(c)
}

const (
	ErrHandoffInvalid   HandoffCode = "CHAT_HANDOFF_INVALID"
	ErrHandoffRefused   HandoffCode = "CHAT_HANDOFF_REFUSED"
	ErrHandoffNonempty  HandoffCode = "CHAT_HANDOFF_NONEMPTY"
	ErrHandoffUnknown   HandoffCode = "CHAT_HANDOFF_UNKNOWN"
	ErrHandoffCancelled HandoffCode = "CHAT_HANDOFF_CANCELLED"
)

// LifecycleCode is a refusal of the owner of the live turns; its text is the code itself.
type LifecycleCode string

func (c LifecycleCode) Error() string {
	return string(c)
}

const (
	ErrLifecycleInvalid     LifecycleCode = "CHAT_LIFECYCLE_INVALID"
	ErrLifecycleUnavailable LifecycleCode = "CHAT_LIFECYCLE_UNAVAILABLE"
	ErrLifecycleMismatch    LifecycleCode = "CHAT_LIFECYCLE_MISMATCH"
	ErrLifecycleBusy        LifecycleCode = "CHAT_LIFECYCLE_BUSY"
	ErrLifecycleUnsettled   LifecycleCode = "CHAT_LIFECYCLE_UNSETTLED"
	ErrLifecycleCancelled   LifecycleCode = "CHAT_LIFECYCLE_CANCELLED"
	ErrLifecycleFrozen      LifecycleCode = "CHAT_LIFECYCLE_FROZEN"
)

// OutputCode is a refusal of the text of an answer; its text is the code itself.
type OutputCode string

func (c OutputCode) Error() string {
	return string(c)
}

const (
	ErrOutputInvalid     OutputCode = "CHAT_OUTPUT_INVALID"
	ErrOutputCorrelation OutputCode = "CHAT_OUTPUT_CORRELATION"
	ErrOutputChanged     OutputCode = "CHAT_OUTPUT_CHANGED"
	ErrOutputCapacity    OutputCode = "CHAT_OUTPUT_CAPACITY"
)

// SessionCode is a refusal of a context and its checkpoints; its text is the code itself.
type SessionCode string

func (c SessionCode) Error() string {
	return string(c)
}

// The refusals of a change of a session.
const (
	ErrCheckpointBindingMismatch   SessionCode = "CHECKPOINT_BINDING_MISMATCH"
	ErrCheckpointOperationMismatch SessionCode = "CHECKPOINT_OPERATION_MISMATCH"
	ErrCheckpointSourceMismatch    SessionCode = "CHECKPOINT_SOURCE_MISMATCH"
	ErrCheckpointStaleEpoch        SessionCode = "CHECKPOINT_STALE_EPOCH"
	ErrContextTransition           SessionCode = "CONTEXT_INVALID_TRANSITION"
)

// The refusals of checkpoint validation and reconciliation.
const (
	ErrCheckpointContentInvalid     SessionCode = "CHECKPOINT_CONTENT_INVALID"
	ErrCheckpointContentOversized   SessionCode = "CHECKPOINT_CONTENT_OVERSIZED"
	ErrCheckpointEnvelopeInvalid    SessionCode = "CHECKPOINT_ENVELOPE_INVALID"
	ErrCheckpointProviderMismatch   SessionCode = "CHECKPOINT_PROVIDER_BINDING_MISMATCH"
	ErrCheckpointSummarizerMismatch SessionCode = "CHECKPOINT_SUMMARIZER_BINDING_MISMATCH"
	ErrCheckpointQuestionsOverflow  SessionCode = "CHECKPOINT_QUESTIONS_OVERFLOW"
	ErrCheckpointSessionIdle        SessionCode = "CHECKPOINT_SESSION_NOT_REQUESTED"
)

// StreamCode is a refusal of the delivery of a turn; its text is the code itself.
type StreamCode string

func (c StreamCode) Error() string {
	return string(c)
}

const (
	ErrStreamInvalid     StreamCode = "CHAT_STREAM_INVALID"
	ErrStreamCorrelation StreamCode = "CHAT_STREAM_CORRELATION"
	ErrStreamOverflow    StreamCode = "CHAT_STREAM_OVERFLOW"
	ErrStreamGap         StreamCode = "CHAT_STREAM_GAP"
	ErrStreamClosed      StreamCode = "CHAT_STREAM_CLOSED"
)

// TurnCode is a refusal of a turn; its text is the code itself.
type TurnCode string

func (c TurnCode) Error() string {
	return string(c)
}

const (
	ErrTurnInvalid     TurnCode = "CHAT_INVALID"
	ErrTurnConflict    TurnCode = "CHAT_CONFLICT"
	ErrTurnTransition  TurnCode = "CHAT_TRANSITION"
	ErrTurnCorrelation TurnCode = "CHAT_CORRELATION"
	ErrTurnSequence    TurnCode = "CHAT_SEQUENCE"
	ErrTurnNoDelta     TurnCode = "CHAT_NO_DELTA"
	ErrTurnUnsettled   TurnCode = "CHAT_UNSETTLED"
	ErrTurnCapacity    TurnCode = "CHAT_CAPACITY"
	ErrTurnNotFound    TurnCode = "CHAT_NOT_FOUND"
)

// SelectionCode is why the policy of a catalogue refuses.
type SelectionCode string

const (
	SelectionInvalid     SelectionCode = "invalid-catalogue"
	SelectionWrongScope  SelectionCode = "account-or-route-changed"
	SelectionStale       SelectionCode = "catalogue-expired"
	SelectionPartial     SelectionCode = "catalogue-incomplete"
	SelectionUnavailable SelectionCode = "model-unavailable"
	SelectionUnsupported SelectionCode = "requirements-unsupported"
	SelectionChanged     SelectionCode = "binding-changed"
)

// SelectionError is a refusal of the selection of a model.
type SelectionError struct {
	Code   SelectionCode
	Detail string
}

func (e *SelectionError) Error() string {
	return string(e.Code) + ": " + e.Detail
}

// TurnRefusal is a start that is known to have admitted nothing. Every other error of
// a start leaves that unknown.
type TurnRefusal struct {
	Code string
	Err  error
}

func (r *TurnRefusal) Error() string { return r.Code }

func (r *TurnRefusal) Unwrap() error { return r.Err }
