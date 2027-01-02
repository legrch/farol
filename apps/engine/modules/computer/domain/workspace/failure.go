package workspace

import (
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Unavailable is the boundary failure for an authority store that cannot
// answer. It names no native cause and never authorizes a retry.
func Unavailable() error {
	return &domain.WorkspaceFailure{
		Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		Source: "authority-store",
		Retry:  "never",
	}
}

// Disclosed is err as it may cross the module boundary. An error without an
// allowlisted code and source is an opaque helper failure.
func Disclosed(err error) error {
	var classified *domain.AuthorityFailure
	if errors.As(err, &classified) && codes[classified.Code] && sources[classified.Source] {
		out := &domain.WorkspaceFailure{
			Code:     classified.Code,
			Source:   classified.Source,
			Retry:    "never",
			Excluded: classified.Excluded,
		}
		// Both fields and their association are allowlisted. Unknown and private
		// native details stay absent, including on other error codes or sources.
		if classified.Code == "WORKSPACE_PATH_REFUSED" && classified.Source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(classified.Stage, classified.Reason) {
			out.Stage, out.Reason = classified.Stage, classified.Reason
			if len(classified.DiagnosticBinding) == 64 {
				if _, err := hex.DecodeString(classified.DiagnosticBinding); err == nil {
					out.DiagnosticBinding = classified.DiagnosticBinding
				}
			}
		}
		return out
	}
	return &domain.WorkspaceFailure{
		Code:   "WORKSPACE_HELPER_FAILED",
		Source: "native-workspace",
		Retry:  "never",
	}
}

var codes = map[string]bool{
	"COMPUTER_WORKSPACE_CATALOGUE_INVALID": true,
	"COMPUTER_WORKSPACE_CONTEXT_CHANGED":   true,
	"COMPUTER_CONTRACT_INVALID":            true,
	"COMPUTER_INSTRUCTION_DEPTH_LIMIT":     true,
	"COMPUTER_INSTRUCTIONS_CHANGED":        true,
	"COMPUTER_INSTRUCTION_BYTE_LIMIT":      true,
	"AUTHORITY_OWNER_MISMATCH":             true,
	"AUTHORITY_TASK_MISMATCH":              true,
	"AUTHORITY_COMPUTER_MISMATCH":          true,
	"AUTHORITY_EXPIRED":                    true,
	"AUTHORITY_INFLATION_DENIED":           true,
	"AUTHORITY_CAPABILITY_DENIED":          true,
	"AUTHORITY_PATH_DENIED":                true,
	"AUTHORITY_NETWORK_DENIED":             true,
	"AUTHORITY_COMMAND_DENIED":             true,
	"AUTHORITY_MUTATION_OWNERSHIP_DENIED":  true,
	"COMPUTER_PARTICIPANT_NOT_FOUND":       true,
	"COMPUTER_APPROVAL_NOT_FOUND":          true,
	"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": true,
	"COMPUTER_APPROVAL_STORE_UNAVAILABLE":  true,
	"COMPUTER_PATH_INVALID":                true,
	"COMPUTER_INVALID_REQUEST":             true,
	"WORKSPACE_INVALID_REQUEST":            true,
	"WORKSPACE_POLICY_TOO_LARGE":           true,
	"WORKSPACE_REQUEST_CANCELLED":          true,
	"WORKSPACE_PATH_REFUSED":               true,
	"WORKSPACE_ROOT_CHANGED":               true,
	"WORKSPACE_NOT_FOUND":                  true,
	"WORKSPACE_NOT_A_FILE":                 true,
	"WORKSPACE_FILE_TOO_LARGE":             true,
	"WORKSPACE_RACE_DETECTED":              true,
	"WORKSPACE_NOT_TEXT":                   true,
	"WORKSPACE_HELPER_FAILED":              true,
}
var sources = map[string]bool{
	"computer-approval":     true,
	"task-admission":        true,
	"task-grant":            true,
	"owner-restriction":     true,
	"unverified-provenance": true,
	"role":                  true,
	"computer-policy":       true,
	"native-host":           true,
	"authority-store":       true,
	"native-workspace":      true,
	"contract":              true,
}

// DisclosedRefusal re-allowlists the code, source and the stage/reason pair of a
// refusal at the module boundary. An unknown code or source degrades to the
// opaque helper failure; an unsafe pair is dropped, as for read failures.
func DisclosedRefusal(code, source, stage, reason string) *domain.WorkspaceFailure {
	if !codes[code] || !sources[source] {
		return &domain.WorkspaceFailure{
			Code:   "WORKSPACE_HELPER_FAILED",
			Source: "native-workspace",
			Retry:  "never",
		}
	}
	out := &domain.WorkspaceFailure{
		Code:   code,
		Source: source,
		Retry:  "never",
	}
	if code == "WORKSPACE_PATH_REFUSED" && source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(stage, reason) {
		out.Stage, out.Reason = stage, reason
	}
	return out
}

// DisclosedSearch is a failed search as the module publishes it.
func DisclosedSearch(err error) error {
	// Search adds the active helper's timeout classification without
	// widening the shared Read/List error allowlist.
	var classified *domain.AuthorityFailure
	if errors.As(err, &classified) && classified.Code == "WORKSPACE_SEARCH_TIMEOUT" && classified.Source == "native-workspace" {
		return &domain.WorkspaceFailure{
			Code:   classified.Code,
			Source: classified.Source,
			Retry:  "never",
		}
	}
	return Disclosed(err)
}

// ContractInvalid refuses a found value that the module does not publish.
func ContractInvalid() error {
	return &domain.WorkspaceFailure{
		Code:   "COMPUTER_CONTRACT_INVALID",
		Source: "contract",
		Retry:  "never",
	}
}

// RouteFailure is a route's refusal in the workspace vocabulary. An unclassified
// error stays itself.
func RouteFailure(err error) error {
	err = authority.RouteRefusal(err)
	var refusal *domain.AuthorityFailure
	if !errors.As(err, &refusal) || refusal == nil {
		return err
	}
	return &domain.WorkspaceFailure{
		Code:   refusal.Code,
		Source: refusal.Source,
		Retry:  "never",
	}
}
