package browse

import (
	"errors"
	"testing"

	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Every failure is answered through the served method, as the desktop reads it. A
// code of "" is an outcome that is not known.
func TestAFailureIsRefusedOnlyWhereTheRootIsKnown(t *testing.T) {
	expired, unavailable := authority.Fail("AUTHORITY_EXPIRED", "computer-approval"), workspace.Unavailable()
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"read":              {&browsesvc.Unread{Cause: authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")}, "WORKSPACE_NOT_FOUND"},
		"read without code": {&browsesvc.Unread{Cause: errors.New("private /path")}, "WORKSPACE_HELPER_FAILED"},
		"read, private":     {&browsesvc.Unread{Cause: authority.Fail("PRIVATE_/path", "native-workspace")}, "WORKSPACE_HELPER_FAILED"},
		// A failure of the reading is none of the root's, whatever it wraps.
		"read, uncertain cause": {&browsesvc.Unread{Cause: &domain.PublicationUncertain{Cause: unavailable}}, "WORKSPACE_HELPER_FAILED"},
		"unclaimed":             {&domain.PublicationRefusal{Cause: unavailable}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, no code":    {&domain.PublicationRefusal{Cause: errors.New("cause")}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, coded":      {&domain.PublicationRefusal{Cause: expired}, "AUTHORITY_EXPIRED"},
		// A classified failure is refused either way.
		"classified":             {expired, "AUTHORITY_EXPIRED"},
		"unclassified":           {unavailable, ""},
		"lost":                   {errors.New("lost"), ""},
		"uncertain":              {&domain.PublicationUncertain{Cause: unavailable}, ""},
		"uncertain, classified":  {&domain.PublicationUncertain{Cause: authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store")}, ""},
		"uncertain, of a read":   {&domain.PublicationUncertain{Cause: &browsesvc.Unread{Cause: expired}}, ""},
		"uncertain, a refusal":   {&domain.PublicationUncertain{Cause: &domain.PublicationRefusal{Cause: expired}}, ""},
		"refusal of uncertainty": {&domain.PublicationRefusal{Cause: &domain.PublicationUncertain{Cause: expired}}, ""},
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
}
