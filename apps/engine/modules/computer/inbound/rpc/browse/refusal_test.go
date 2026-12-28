package browse

import (
	"context"
	"errors"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// Every failure is answered through the served method, as the desktop reads it. A
// code of "" is an outcome that is not known.
func TestAFailureIsRefusedOnlyWhereTheRootIsKnown(t *testing.T) {
	expired, unavailable := authority.Fail("AUTHORITY_EXPIRED", "computer-approval"), workspacect.StoreUnavailable()
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"read":              {&service.Unread{Cause: authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")}, "WORKSPACE_NOT_FOUND"},
		"read without code": {&service.Unread{Cause: errors.New("private /path")}, "WORKSPACE_HELPER_FAILED"},
		"read, private":     {&service.Unread{Cause: authority.Fail("PRIVATE_/path", "native-workspace")}, "WORKSPACE_HELPER_FAILED"},
		// A failure of the reading is none of the root's, whatever it wraps.
		"read, uncertain cause": {&service.Unread{Cause: &publicationsvc.Uncertain{Cause: unavailable}}, "WORKSPACE_HELPER_FAILED"},
		"unclaimed":             {&publicationsvc.Refusal{Cause: unavailable}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, no code":    {&publicationsvc.Refusal{Cause: errors.New("cause")}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unclaimed, coded":      {&publicationsvc.Refusal{Cause: expired}, "AUTHORITY_EXPIRED"},
		// A classified failure is refused either way.
		"classified":             {expired, "AUTHORITY_EXPIRED"},
		"unclassified":           {unavailable, ""},
		"lost":                   {errors.New("lost"), ""},
		"uncertain":              {&publicationsvc.Uncertain{Cause: unavailable}, ""},
		"uncertain, classified":  {&publicationsvc.Uncertain{Cause: authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store")}, ""},
		"uncertain, of a read":   {&publicationsvc.Uncertain{Cause: &service.Unread{Cause: expired}}, ""},
		"uncertain, a refusal":   {&publicationsvc.Uncertain{Cause: &publicationsvc.Refusal{Cause: expired}}, ""},
		"refusal of uncertainty": {&publicationsvc.Refusal{Cause: &publicationsvc.Uncertain{Cause: expired}}, ""},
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
