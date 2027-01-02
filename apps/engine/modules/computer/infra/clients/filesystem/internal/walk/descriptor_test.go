package walk

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestOpenPermissionErrorsAreClassifiedWithoutRawDetails(t *testing.T) {
	for _, cause := range []error{unix.EACCES, unix.EPERM} {
		var failure *domain.AuthorityFailure
		if !errors.As(OpenAtError(cause, "target"), &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Stage != "target" || failure.Reason != "os_permission_denied" || failure.Retry != "never" {
			t.Fatalf("wrong permission classification: %+v", failure)
		}
	}
	rootfixture.Code(t, OpenAtError(unix.ENOENT, "target"), "WORKSPACE_NOT_FOUND")
}
