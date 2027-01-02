// Package browse holds the rules of looking into an approved folder that need
// no lock, clock or IO: what of a failure may leave its owner and which relative
// path names something inside the folder.
package browse

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// CurrentFailure preserves classified current-authority refusals, including
// refusals before a snapshot is available. Raw store diagnostics never leave
// this adapter seam.
func CurrentFailure(err error) error {
	var f *domain.AuthorityFailure
	if errors.As(err, &f) && f != nil {
		switch f.Source {
		case "computer-approval", "computer-policy", "authority-store":
			switch f.Code {
			case "COMPUTER_APPROVAL_NOT_FOUND", "COMPUTER_APPROVAL_INVALID", "COMPUTER_APPROVAL_STORE_UNAVAILABLE",
				"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH",
				"AUTHORITY_EXPIRED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED":
				return authority.Fail(f.Code, f.Source)
			}
		}
	}
	return Unavailable()
}

// Disclosed is what of a failure of the browsing may leave its owner: only
// allowlisted codes and sources cross, anything else is a failed helper.
// excluded says that an exclusion refuses the path.
func Disclosed(err error) (code, source string, excluded bool) {
	var classified *domain.AuthorityFailure
	if errors.As(err, &classified) && classified != nil && codes[classified.Code] && sources[classified.Source] {
		return classified.Code, classified.Source, classified.Excluded
	}
	return "WORKSPACE_HELPER_FAILED", "native-workspace", false
}

var codes = map[string]bool{
	"COMPUTER_APPROVAL_INVALID":            true,
	"COMPUTER_APPROVAL_NOT_FOUND":          true,
	"COMPUTER_APPROVAL_STORE_UNAVAILABLE":  true,
	"AUTHORITY_OWNER_MISMATCH":             true,
	"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": true,
	"COMPUTER_INVALID_REQUEST":             true,
	"COMPUTER_PATH_INVALID":                true,
	"AUTHORITY_EXPIRED":                    true,
	"AUTHORITY_CAPABILITY_DENIED":          true,
	"AUTHORITY_PATH_DENIED":                true,
	"AUTHORITY_COMPUTER_MISMATCH":          true,
	"WORKSPACE_INVALID_REQUEST":            true,
	"WORKSPACE_POLICY_TOO_LARGE":           true,
	"WORKSPACE_REQUEST_CANCELLED":          true,
	"WORKSPACE_PATH_REFUSED":               true,
	"WORKSPACE_ROOT_CHANGED":               true,
	"WORKSPACE_NOT_FOUND":                  true,
	"WORKSPACE_RACE_DETECTED":              true,
	"WORKSPACE_HELPER_FAILED":              true,
	"WORKSPACE_FILE_TOO_LARGE":             true,
	"WORKSPACE_NOT_TEXT":                   true,
	"WORKSPACE_NOT_A_FILE":                 true,
	"WORKSPACE_SEARCH_TIMEOUT":             true,
}

var sources = map[string]bool{
	"computer-approval": true,
	"authority-store":   true,
	"computer-policy":   true,
	"native-workspace":  true,
	"contract":          true,
}

// Unavailable is the failure of a browsing whose authority cannot be read.
func Unavailable() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}
