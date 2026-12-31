package settings

import (
	"errors"
	"fmt"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestOnlyARuledRefusalKeepsItsCode(t *testing.T) {
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"a rule":             {FolderMissing, "WORKSPACE_NOT_FOUND"},
		"a wrapped rule":     {fmt.Errorf("x: %w", AuthorityMoved), "AUTHORITY_CHANGE_IN_PROGRESS"},
		"a record":           {connector.RefusedAppChanged, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
		"a record unlisted":  {connector.RefusedAppNotReady, CodeUnavailable},
		"a refusal unlisted": {Refusal("OTHER"), CodeUnavailable},
		"any other":          {errors.New("x"), CodeUnavailable},
	} {
		if got := RuleCode(row.err); got != row.code {
			t.Error(name, got)
		}
	}
}
