package walk

import "github.com/legrch/farol/apps/engine/modules/computer/domain"

// Refusal is a failure of code that is never retried.
func Refusal(code string) error {
	return &domain.AuthorityFailure{
		Code:   code,
		Source: "native-workspace",
		Retry:  "never",
	}
}

// PermissionDenied is the category of a path the operating system refused.
const PermissionDenied = "os_permission_denied"

// PathRefusal records only fixed categories, never native error text or paths.
func PathRefusal(stage, reason string) error {
	return &domain.AuthorityFailure{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Retry:  "never",
		Stage:  stage,
		Reason: reason,
	}
}
