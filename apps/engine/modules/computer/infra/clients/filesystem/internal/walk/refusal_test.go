package walk

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestPathRefusalKeepsFixedCategories(t *testing.T) {
	var failure *domain.AuthorityFailure
	if !errors.As(PathRefusal("target", PermissionDenied), &failure) || *failure != (domain.AuthorityFailure{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Retry:  "never",
		Stage:  "target",
		Reason: "os_permission_denied",
	}) {
		t.Fatalf("%+v", failure)
	}
}
