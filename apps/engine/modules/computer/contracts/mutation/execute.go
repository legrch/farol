package mutation

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type Receipt struct {
	Operation, RelativePath string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
}
type OutcomeFailure struct{ Code, Source, Retry string }

func boundary(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) && allowedCode(f.Code) && allowedSource(f.Source) {
		return &Failure{Code: f.Code, Source: f.Source, Retry: "never"}
	}
	return &Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}
func allowedCode(code string) bool {
	if domain.NativeCode(code) {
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
