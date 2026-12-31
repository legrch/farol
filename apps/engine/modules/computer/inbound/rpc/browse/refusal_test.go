package browse

import (
	"context"
	"errors"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Every failure is answered through the served method, as the desktop reads it. A
// code of "" is an outcome that is not known.
func TestAFailureIsRefusedOnlyWhereTheRootIsKnown(t *testing.T) {
	expired, unavailable := authority.Fail("AUTHORITY_EXPIRED", "computer-approval"), workspacedomain.Unavailable()
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"read":              {&service.Unread{Cause: authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")}, "WORKSPACE_NOT_FOUND"},
		"read without code": {&service.Unread{Cause: errors.New("private /path")}, "WORKSPACE_HELPER_FAILED"},
		"read, private":     {&service.Unread{Cause: authority.Fail("PRIVATE_/path", "native-workspace")}, "WORKSPACE_HELPER_FAILED"},
		// A failure of the reading is none of the root's, whatever it wraps.
		"read, uncertain cause": {&service.Unread{Cause: &publicationrules.Uncertain{Cause: unavailable}}, "WORKSPACE_HELPER_FAILED"},
		"unclaimed":             {&publicationrules.Refusal{Cause: unavailable}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, no code":    {&publicationrules.Refusal{Cause: errors.New("cause")}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, coded":      {&publicationrules.Refusal{Cause: expired}, "AUTHORITY_EXPIRED"},
		// A classified failure is refused either way.
		"classified":             {expired, "AUTHORITY_EXPIRED"},
		"unclassified":           {unavailable, ""},
		"lost":                   {errors.New("lost"), ""},
		"uncertain":              {&publicationrules.Uncertain{Cause: unavailable}, ""},
		"uncertain, classified":  {&publicationrules.Uncertain{Cause: authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store")}, ""},
		"uncertain, of a read":   {&publicationrules.Uncertain{Cause: &service.Unread{Cause: expired}}, ""},
		"uncertain, a refusal":   {&publicationrules.Uncertain{Cause: &publicationrules.Refusal{Cause: expired}}, ""},
		"refusal of uncertainty": {&publicationrules.Refusal{Cause: &publicationrules.Uncertain{Cause: expired}}, ""},
	} {
		out, err := call(t.Context(), served(t, &folders{fails: row.err}), "", asked)
		if row.code == "" {
			if out != nil || !errors.Is(err, row.err) {
				t.Error(name, "became known", out, err)
			}
			continue
		}
		if err != nil || out == nil || out.Status != "refused" || out.Code != row.code || out.Data != nil {
			t.Error(name, out, err)
		}
	}
	if err := ended[struct{}](nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
