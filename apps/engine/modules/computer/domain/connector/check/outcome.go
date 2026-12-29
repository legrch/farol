package check

// Page is the terminal report of the browser. Intent alone does not prove a
// click. A positive acknowledgement always outweighs a later page refusal.
type Page struct {
	Dispatched   bool
	Stage        string
	SignedOut    bool
	State, Code  string
	Acknowledged bool
}

const (
	Observe  = "observe"
	Verified = "verified"
	Refused  = "refused"
	Unknown  = "unknown"
)

type Journal struct {
	Phase                     string
	Settling, Receipt, Replay bool
	Attachment                string
}

type Withdrawal struct {
	Changed, Failed bool
}

type Decision struct {
	Outcome, Code  string
	Clear, Inspect bool
}

const checkUnknownCode = "CONNECTION_CHECK_OUTCOME_UNKNOWN"

// DecideJournal requires a Go receipt to settle a possible Send.
func DecideJournal(j Journal) Decision {
	switch {
	case j.Settling && !j.Replay:
		return Decision{Outcome: Observe}
	case !j.Settling && j.Phase == "verified" && j.Receipt:
		switch {
		case j.Replay || j.Attachment == "recorded" || j.Attachment == "unverified":
			return Decision{Outcome: Verified}
		case j.Attachment == "unsaved":
			return Decision{Outcome: Unknown, Code: "SETTINGS_WRITE_FAILED"}
		}
	case j.Replay && j.Phase == "refused_before_send":
		return Decision{Outcome: Refused, Code: "CONNECTION_CHECK_BLOCKED"}
	}
	return Decision{Outcome: Unknown, Code: checkUnknownCode}
}

// DecideAttempt checks the page against the journal's dispatch intent.
func DecideAttempt(page Page, dispatch bool) Decision {
	switch {
	case dispatch:
		return Decision{Outcome: Observe}
	case !page.Dispatched && !page.Acknowledged && (page.beforeSubmit() || page.State == "document"):
		return Decision{Outcome: Refused, Code: pageCode(page, false)}
	default:
		return Decision{Outcome: Unknown, Code: checkUnknownCode}
	}
}

// DecideVerification answers the app report before and after withdrawal.
func DecideVerification(page Page, claim string, ownMark bool, withdrawal Withdrawal) Decision {
	const unsettled = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	switch {
	case page.State == "preflight" && claim == "none" && !page.Acknowledged && !page.Dispatched:
		switch {
		case page.Stage == "binding-invalidated":
			return Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_NOT_READY"}
		case page.SignedOut:
			return Decision{Outcome: Refused, Code: "CHATGPT_SIGN_IN_REQUIRED"}
		default:
			return Decision{Outcome: Refused, Code: "CHATGPT_ROUTE_UNAVAILABLE"}
		}
	case claim == "unknown" || withdrawal.Failed:
		return Decision{Outcome: Unknown, Code: unsettled}
	case !page.Dispatched && !page.Acknowledged && page.beforeSubmit():
		if withdrawal.Changed {
			return Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}
		}
		return Decision{Outcome: Refused, Code: pageCode(page, true), Inspect: true, Clear: claim == "done" && ownMark}
	case claim == "done":
		return Decision{Outcome: Observe}
	case page.State == "outcome_unknown" || page.Acknowledged || page.Dispatched || page.State == "threw" || page.State == "receipt_confirmed":
		return Decision{Outcome: Unknown, Code: unsettled}
	default:
		return Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE"}
	}
}

func (page Page) beforeSubmit() bool {
	return page.State == "failed_before_submit" || page.State == "not_authenticated"
}

func pageCode(page Page, app bool) string {
	switch page.Code {
	case "CHATGPT_PAGE_UNREACHABLE":
		return "CHATGPT_ROUTE_UNAVAILABLE"
	case "CHATGPT_SIGN_IN_REQUIRED", "CHATGPT_TASK_IN_PROGRESS",
		"CHATGPT_COMPOSER_DRAFT_PRESENT", "CHATGPT_COMPOSER_UNAVAILABLE", "CHATGPT_UI_UNRECOGNIZED",
		"CHATGPT_APP_SELECTION_MISSING", "CHATGPT_APP_SELECTION_AMBIGUOUS",
		"CHATGPT_APP_SELECTION_CONFLICT", "CHATGPT_APP_SELECTION_LOST":
		return page.Code
	case "CHATGPT_TEMPORARY_CHAT_REQUIRED", "CHATGPT_INSTANT_MODEL_REQUIRED":
		if app || page.State == "document" {
			return page.Code
		}
	case "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CONNECTION_CHECK_HOST_NOT_READY",
		"CONNECTOR_APP_TARGET_REQUIRED", "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
		"CONNECTION_CHECK_RUNTIME_NOT_RUNNING", "CONNECTION_CHECK_SETUP_UNRESOLVED",
		"CONNECTION_CHECK_BLOCKED", "CONNECTION_CHECK_ALREADY_ATTEMPTED", "CONNECTION_CHECK_OWNER_CHANGED":
		if page.State == "document" {
			return page.Code
		}
	}
	if app {
		return "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"
	}
	return "CONNECTION_CHECK_PREREQUISITES_REQUIRED"
}
