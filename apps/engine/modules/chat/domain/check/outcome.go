package check

import "github.com/legrch/farol/apps/engine/modules/chat/domain/operation"

// Page contains no message text or identifiers. The phase describes the click,
// independently of the durable permission to try it.
type Page struct {
	Phase, Event       string
	NotDispatched      bool
	IntentRefusal      string
	Deltas, Characters int64
}

// Judge answers the journal result and any more specific cause for the window.
// Only positive evidence that the click never left can settle a stored intent
// as unsent. An impossible observation leaves the attempt for recovery.
func Judge(p Page, intended bool) (operation.Result, string, error) {
	if err := p.validate(intended); err != nil {
		return operation.Result{}, "", err
	}
	state, code := p.message()
	cause, err := p.cause(intended, state)
	if err != nil {
		return operation.Result{}, "", err
	}
	return operation.Result{State: state, Code: code, Deltas: p.Deltas, Characters: p.Characters}, cause, nil
}

func (p Page) validate(intended bool) error {
	if p.Deltas < 0 || p.Characters < 0 || p.Deltas > operation.MaxInteger || p.Characters > operation.MaxInteger {
		return operation.ErrValue
	}
	switch p.Phase {
	case "not_attempted":
	case "awaiting_acknowledgement", "submitted":
		if !intended {
			return operation.ErrTransition
		}
	default:
		return operation.ErrTransition
	}
	if p.NotDispatched && p.Event != "throw" && p.Event != "document" {
		return operation.ErrValue
	}
	if !p.mayHaveSent() && (p.Deltas != 0 || p.Characters != 0) {
		return operation.ErrTransition
	}
	switch p.Event {
	case "click":
		if p.Phase != "submitted" || p.Deltas != 0 || p.Characters != 0 {
			return operation.ErrTransition
		}
	case "session":
		if intended {
			return operation.ErrTransition
		}
	case "throw", "document", "CHATGPT_SIGN_IN_REQUIRED", "CHATGPT_TASK_CANCELLED":
	default:
		if lostAfterClick(p.Event) {
			if !p.mayHaveSent() {
				return operation.ErrTransition
			}
		} else if !refusedBeforeClick(p.Event) {
			return operation.ErrValue
		}
	}
	return nil
}

// A runner refusal belongs to this script. It cannot clear a prior click.
func (p Page) mayHaveSent() bool {
	return p.Phase == "submitted" || p.Phase == "awaiting_acknowledgement" && !p.NotDispatched
}

func (p Page) message() (operation.State, string) {
	if p.Event == "click" {
		return operation.SendRequested, ""
	}
	if p.mayHaveSent() {
		switch {
		case p.Event == "document", p.Event == "CHATGPT_SIGN_IN_REQUIRED":
			return operation.OutcomeUnknown, "CHATGPT_TASK_PAGE_LOST"
		case lostAfterClick(p.Event):
			return operation.OutcomeUnknown, p.Event
		default:
			return operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"
		}
	}
	switch p.Event {
	case "document":
		return operation.FailedBeforeSubmit, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
	case "throw", "session":
		return operation.FailedBeforeSubmit, "CHATGPT_SUBMIT_UNAVAILABLE"
	case "CHATGPT_SIGN_IN_REQUIRED":
		return operation.NotAuthenticated, p.Event
	default:
		return operation.FailedBeforeSubmit, p.Event
	}
}

func (p Page) cause(intended bool, state operation.State) (string, error) {
	if p.IntentRefusal == "" {
		if p.Event == "session" {
			return "CONNECTOR_APP_VERIFICATION_STATE_CHANGED", nil
		}
		return "", nil
	}
	if intended || state != operation.FailedBeforeSubmit || p.Event == "session" {
		return "", operation.ErrTransition
	}
	switch p.IntentRefusal {
	case "CONNECTION_CHECK_HOST_NOT_READY",
		"CONNECTION_CHECK_SETUP_UNRESOLVED",
		"CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
		"CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
		"CONNECTOR_APP_TARGET_REQUIRED",
		"CONNECTION_CHECK_OWNER_CHANGED",
		"CONNECTION_CHECK_ALREADY_ATTEMPTED",
		"CONNECTOR_APP_VERIFICATION_STATE_CHANGED":
		return p.IntentRefusal, nil
	default:
		return "CHATGPT_TASK_JOURNAL_FAILED", nil
	}
}

func lostAfterClick(code string) bool {
	switch code {
	case "CHATGPT_TASK_PAGE_LOST",
		"CHATGPT_TASK_CANCELLED",
		"CHATGPT_TASK_ERROR",
		"CHATGPT_USAGE_LIMITED",
		"CHATGPT_TASK_OUTPUT_CHANGED",
		"CHATGPT_TASK_TIMEOUT":
		return true
	}
	return false
}

func refusedBeforeClick(code string) bool {
	switch code {
	case "CHATGPT_TASK_IN_PROGRESS",
		"CHATGPT_PAGE_UNREACHABLE",
		"CHATGPT_UI_UNRECOGNIZED",
		"CHATGPT_COMPOSER_UNAVAILABLE",
		"CHATGPT_SUBMIT_UNAVAILABLE",
		"CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT",
		"CHATGPT_APP_TARGET_INVALID",
		"CHATGPT_APP_SELECTION_MISSING",
		"CHATGPT_APP_SELECTION_AMBIGUOUS",
		"CHATGPT_APP_SELECTION_CONFLICT",
		"CHATGPT_APP_SELECTION_LOST",
		"CHATGPT_COMPOSER_DRAFT_PRESENT",
		"CHATGPT_TEMPORARY_CHAT_REQUIRED",
		"CHATGPT_INSTANT_MODEL_REQUIRED",
		"CHATGPT_ATTACHMENT_CONTROL_UNAVAILABLE",
		"CHATGPT_ATTACHMENT_UPLOAD_FAILED",
		"CHATGPT_ATTACHMENT_UPLOAD_TIMEOUT":
		return true
	}
	return false
}
