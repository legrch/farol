package browse

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Only an allowlisted code and source leave the browsing; an exclusion is told.
func TestOnlyAllowlistedFailuresAreDisclosed(t *testing.T) {
	excluded := &domain.AuthorityFailure{
		Code:     "AUTHORITY_PATH_DENIED",
		Source:   "computer-policy",
		Excluded: true,
	}
	if code, source, told := Disclosed(excluded); code != "AUTHORITY_PATH_DENIED" || source != "computer-policy" || !told {
		t.Fatal("an exclusion was not told", code, source, told)
	}
	var typedNil *domain.AuthorityFailure
	for _, hidden := range []error{nil, typedNil, errors.New("private /path credential text"), authority.Fail("PRIVATE_PATH_/secret", "native-workspace"),
		authority.Fail("PRIVATE_CODE", "native-workspace"), authority.Fail("WORKSPACE_PATH_REFUSED", "private /path"), authority.Fail("WORKSPACE_NOT_TEXT", "private source"),
		&domain.AuthorityFailure{
			Code:     "PRIVATE_CODE",
			Source:   "native-workspace",
			Excluded: true,
		}} {
		if code, source, told := Disclosed(hidden); code != "WORKSPACE_HELPER_FAILED" || source != "native-workspace" || told {
			t.Fatal("private diagnostics leaked", code, source, told)
		}
	}
	for code, source := range map[string]string{
		"AUTHORITY_EXPIRED":                    "computer-approval",
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": "authority-store",
		"WORKSPACE_FILE_TOO_LARGE":             "native-workspace",
		"WORKSPACE_NOT_TEXT":                   "native-workspace",
		"WORKSPACE_NOT_A_FILE":                 "native-workspace",
		"WORKSPACE_ROOT_CHANGED":               "native-workspace",
		"WORKSPACE_PATH_REFUSED":               "native-workspace",
		"WORKSPACE_SEARCH_TIMEOUT":             "native-workspace",
	} {
		wrapped := fmt.Errorf("private wrapper: %w", &domain.AuthorityFailure{
			Code:   code,
			Source: source,
			Retry:  "private retry",
		})
		if got, from, told := Disclosed(wrapped); got != code || from != source || told {
			t.Fatal("a classified refusal was lost", got, from, told)
		}
	}
}

func TestCurrentAuthorityKeepsOnlyItsOwnRefusals(t *testing.T) {
	var typedNil *domain.AuthorityFailure
	for _, tc := range []struct {
		err    error
		code   string
		source string
	}{
		{authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-approval"), "COMPUTER_APPROVAL_NOT_FOUND", "computer-approval"},
		{authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"), "AUTHORITY_COMPUTER_MISMATCH", "computer-policy"},
		{fmt.Errorf("wrapped: %w", authority.Fail("AUTHORITY_EXPIRED", "authority-store")), "AUTHORITY_EXPIRED", "authority-store"},
		{authority.Fail("AUTHORITY_EXPIRED", "native-workspace"), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"},
		{authority.Fail("PRIVATE_CODE", "computer-approval"), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"},
		{errors.New("private"), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"},
		{typedNil, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"},
	} {
		var failure *domain.AuthorityFailure
		if !errors.As(CurrentFailure(tc.err), &failure) || failure.Code != tc.code || failure.Source != tc.source {
			t.Error(tc.err, failure)
		}
	}
}
