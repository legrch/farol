package mutation

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Disclosed is what a neighbour is told of an engine's error: only allowlisted
// codes and sources cross. Any other error, and none at all, is an unknown
// outcome.
func Disclosed(err error) (code, source string) {
	var f *authority.Failure
	if errors.As(err, &f) && f != nil && (approvalFailure(f) || allowedCode(f.Code) && allowedSource(f.Source)) {
		return f.Code, f.Source
	}
	return "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store"
}

// approvalFailure reports a failure of the approval itself, whose codes cross
// from no other source.
func approvalFailure(f *authority.Failure) bool {
	if f.Source != "computer-approval" {
		return false
	}
	switch f.Code {
	case "COMPUTER_APPROVAL_INVALID", "COMPUTER_PATH_INVALID", "COMPUTER_APPROVAL_STORE_UNAVAILABLE":
		return true
	}
	return false
}

func allowedCode(code string) bool {
	if NativeCode(code) {
		return true
	}
	switch code {
	case "COMPUTER_INVALID_REQUEST", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND", "COMPUTER_MUTATION_STORE_UNAVAILABLE", "COMPUTER_MUTATION_FINGERPRINT_FAILED", "COMPUTER_MUTATION_OPERATION_CONFLICT", "COMPUTER_MUTATION_OPERATION_NOT_FOUND", "COMPUTER_MUTATION_IN_PROGRESS",
		"AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED":
		return true
	}
	return false
}

func allowedSource(source string) bool {
	switch source {
	case "contract", "authority-store", "operation-store", "native-workspace", "computer-approval", "task-admission", "task-grant", "owner-restriction", "role", "computer-policy", "native-host":
		return true
	}
	return false
}

// Boundary marks an error the mutation contract maps at its boundary, as it
// maps the engine's own errors. Every other error passes it unchanged.
type Boundary struct{ Err error }

func (e *Boundary) Error() string {
	if e.Err == nil {
		return "connector_mutation_boundary"
	}
	return e.Err.Error()
}

func (e *Boundary) Unwrap() error { return e.Err }

// Bounded is a refusal of the mutation contract, marked for its boundary.
func Bounded(code, source string) error {
	return &Boundary{Err: authority.Fail(code, source)}
}

// InvalidRequest refuses a request the mutation contract does not admit.
func InvalidRequest() error {
	return Bounded("COMPUTER_INVALID_REQUEST", "contract")
}

// UnknownOutcome says that whether the edit took effect is not known.
func UnknownOutcome() error {
	return Bounded("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store")
}
