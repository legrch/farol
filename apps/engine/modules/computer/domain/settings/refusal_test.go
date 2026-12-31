package settings

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestOnlyARuledRefusalKeepsItsCode(t *testing.T) {
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"a rule":             {domain.ErrFolderMissing, "WORKSPACE_NOT_FOUND"},
		"a wrapped rule":     {fmt.Errorf("x: %w", domain.ErrAuthorityMoved), "AUTHORITY_CHANGE_IN_PROGRESS"},
		"a record":           {domain.ErrConnectorAppChanged, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
		"a record unlisted":  {domain.ErrConnectorAppNotReady, CodeUnavailable},
		"a refusal unlisted": {domain.SettingsRefusal("OTHER"), CodeUnavailable},
		"any other":          {errors.New("x"), CodeUnavailable},
	} {
		if got := RuleCode(row.err); got != row.code {
			t.Error(name, got)
		}
	}
}
