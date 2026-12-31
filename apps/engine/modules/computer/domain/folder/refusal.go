// Package folder holds the rules of the owner's folder commands that change no
// saved value by themselves: the refusal codes the renderer knows and what a
// pick and a preview of an edit are worth and for how long. The changes of the
// saved document are the rules of domain/settings.
package folder

import (
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// The codes of the folder commands, as the desktop has always spelled them.
const (
	CodeUnavailable     = "SETTINGS_UNAVAILABLE"
	CodeInput           = "SETTINGS_INPUT_INVALID"
	CodeWriteFailed     = "SETTINGS_WRITE_FAILED"
	CodeAuthority       = "AUTHORITY_CHANGE_IN_PROGRESS"
	CodeConnector       = "CONNECTOR_STOP_REQUIRED"
	CodeCancelled       = "WORKSPACE_PICKER_CANCELLED"
	CodeSelection       = "WORKSPACE_SELECTION_INVALID"
	CodeNotFound        = "WORKSPACE_NOT_FOUND"
	CodeRootChanged     = "WORKSPACE_ROOT_CHANGED"
	CodePathRefused     = "WORKSPACE_PATH_REFUSED"
	CodePathExcluded    = "WORKSPACE_PATH_EXCLUDED"
	CodeVerification    = "WORKSPACE_VERIFICATION_FAILED"
	CodeUnverified      = "WORKSPACE_VERIFICATION_REQUIRED"
	CodeReadFailed      = "WORKSPACE_READ_FAILED"
	CodeWriteApproval   = "WORKSPACE_WRITE_APPROVAL_REQUIRED"
	CodeFileCancelled   = "WORKSPACE_FILE_PICKER_CANCELLED"
	CodeFileInvalid     = "WORKSPACE_FILE_SELECTION_INVALID"
	CodeInProgress      = "WORKSPACE_MUTATION_IN_PROGRESS"
	CodeResultPending   = "WORKSPACE_MUTATION_RESULT_PENDING"
	CodeNotPending      = "WORKSPACE_MUTATION_NOT_PENDING"
	CodeNotAdmitted     = "WORKSPACE_MUTATION_NOT_ADMITTED"
	CodePreviewNotFound = "WORKSPACE_MUTATION_PREVIEW_NOT_FOUND"
	CodePreviewExpired  = "WORKSPACE_MUTATION_PREVIEW_EXPIRED"
	CodeMutationFailed  = "WORKSPACE_MUTATION_FAILED"
	CodeMutationUnknown = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
)

// Failure is a lower owner's refusal of a read, with its own code. Unknown says
// the call may not have reached its end.
type Failure struct {
	Code    string
	Unknown bool
}

func (f *Failure) Error() string { return f.Code }

// Table maps a lower owner's code to the one the renderer knows: a kept code
// stands for itself, a renamed one for its new name and any other for the
// fallback.
type Table struct {
	Kept     []string
	Renamed  map[string]string
	Fallback string
}

// Code is the renderer's code for one lower code.
func (t Table) Code(code string) string {
	if renamed, ok := t.Renamed[code]; ok {
		return renamed
	}
	if slices.Contains(t.Kept, code) {
		return code
	}
	return t.Fallback
}

// Reads maps the refusals of an inspection, a list, a search and a snapshot. An
// approval that is not in force, or does not cover the read, is no failed read:
// the folder was not looked into, and nothing is wrong with it. A path that the
// owner excluded keeps its own code: that refusal is his, and it lasts.
var Reads = Table{
	Kept: []string{
		CodePathRefused, CodePathExcluded, CodeRootChanged, CodeNotFound, "WORKSPACE_NOT_A_FILE",
		"WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_NOT_TEXT", "WORKSPACE_SEARCH_TIMEOUT",
	},
	Renamed: map[string]string{
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": CodeUnavailable,
		"COMPUTER_APPROVAL_STORE_UNAVAILABLE":  CodeUnavailable,
		"COMPUTER_APPROVAL_NOT_FOUND":          CodeUnavailable,
		"COMPUTER_APPROVAL_INVALID":            CodeUnavailable,
		"AUTHORITY_OWNER_MISMATCH":             CodeUnavailable,
		"AUTHORITY_COMPUTER_MISMATCH":          CodeUnavailable,
		"AUTHORITY_EXPIRED":                    CodeUnavailable,
		"AUTHORITY_CAPABILITY_DENIED":          CodeUnavailable,
		"AUTHORITY_PATH_DENIED":                CodeUnavailable,
	},
	Fallback: CodeReadFailed,
}

// Commands maps the refusals of a workspace command.
var Commands = Table{
	Kept: []string{
		"WORKSPACE_COMMAND_CANCELLED", "WORKSPACE_COMMAND_TIMEOUT", "WORKSPACE_COMMAND_OUTPUT_TOO_LARGE",
		"WORKSPACE_NOT_GIT_REPOSITORY", "WORKSPACE_GIT_HEAD_UNBORN", CodeRootChanged,
		"WORKSPACE_GIT_METADATA_NOT_APPROVED", "WORKSPACE_GIT_ALTERNATES_UNSUPPORTED",
		"WORKSPACE_INDEX_CHANGED_DURING_SNAPSHOT", "WORKSPACE_CHANGED_DURING_SNAPSHOT",
		"WORKSPACE_TRACKED_LIST_TOO_LARGE", "WORKSPACE_TRACKED_PATH_UNSUPPORTED", "WORKSPACE_SNAPSHOT_TOO_LARGE",
		"WORKSPACE_SNAPSHOT_CROSS_VOLUME", "WORKSPACE_SNAPSHOT_CLONE_UNSUPPORTED", CodePathRefused, CodeNotFound,
	},
	Renamed: map[string]string{
		"AUTHORITY_CAPABILITY_DENIED":            "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
		"AUTHORITY_COMMAND_DENIED":               "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
		"AUTHORITY_PATH_DENIED":                  "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
		"WORKSPACE_COMMAND_UNSUPPORTED":          "WORKSPACE_COMMAND_UNAVAILABLE",
		"WORKSPACE_COMMAND_SANDBOX_UNAVAILABLE":  "WORKSPACE_COMMAND_UNAVAILABLE",
		"WORKSPACE_COMMAND_EXECUTABLE_UNTRUSTED": "WORKSPACE_COMMAND_UNAVAILABLE",
	},
	Fallback: "WORKSPACE_COMMAND_FAILED",
}

// Mutations maps the failure of a guarded edit.
var Mutations = Table{
	Kept: []string{
		CodePathRefused, CodeRootChanged, CodeNotFound, "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE",
		"WORKSPACE_NOT_TEXT", "WORKSPACE_MUTATION_CONFLICT", "WORKSPACE_EDIT_NO_MATCH", "WORKSPACE_EDIT_NOT_UNIQUE",
		"WORKSPACE_METADATA_NOT_KEPT", CodeMutationUnknown,
	},
	Renamed: map[string]string{
		"COMPUTER_MUTATION_OPERATION_CONFLICT": "WORKSPACE_MUTATION_CONFLICT",
		"AUTHORITY_CAPABILITY_DENIED":          CodeWriteApproval,
		"AUTHORITY_MUTATION_OWNERSHIP_DENIED":  CodeWriteApproval,
		"AUTHORITY_PATH_DENIED":                CodeWriteApproval,
	},
	Fallback: CodeMutationFailed,
}

// Causes are the codes an inspection or a list may name before Reads maps
// them. Any other error text never becomes a code.
var Causes = Table{
	Kept: []string{
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_APPROVAL_STORE_UNAVAILABLE",
		"COMPUTER_APPROVAL_NOT_FOUND", "COMPUTER_APPROVAL_INVALID",
		"AUTHORITY_OWNER_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED",
		"AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", CodePathRefused, CodePathExcluded, CodeRootChanged, CodeNotFound,
		"WORKSPACE_RACE_DETECTED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_REQUEST_CANCELLED",
		"WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE",
	},
	Fallback: CodeReadFailed,
}

// Unapproved reports a read that the approval refused before it began: nothing
// was learned about the folder.
func Unapproved(code string) bool {
	shown := Reads.Code(code)
	return shown == CodeUnavailable || shown == CodePathExcluded
}

// Withdraws reports an inspection refusal after which the folder's saved check
// no longer describes it.
func Withdraws(code string) bool {
	return code == CodeRootChanged || code == CodeNotFound || code == CodePathRefused
}

// Cause is the code a failed inspection or list is judged by.
func Cause(err error) string {
	var failure *Failure
	if errors.As(err, &failure) {
		return Causes.Code(failure.Code)
	}
	return CodeReadFailed
}

// Disclosed is the code of a failed search or snapshot: only a refusal names
// its own.
func Disclosed(err error) string {
	var failure *Failure
	if errors.As(err, &failure) && !failure.Unknown {
		return failure.Code
	}
	return CodeReadFailed
}

// Unpublished is a failure of the publication owner in the folder commands'
// form. Only its Refusal proves that nothing happened; anything else stays as it
// is, which leaves the read or the edit unknown.
func Unpublished(err error) error {
	var refusal *publication.Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	var classified *authority.Failure
	if errors.As(err, &classified) {
		return &Failure{Code: classified.Code}
	}
	return &Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
}
