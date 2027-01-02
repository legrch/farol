package request

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestEveryChangeOfTheFoldersNamesItsRule(t *testing.T) {
	revision := uint64(3)
	for _, row := range []struct {
		change   Change
		kind     string
		skip     bool
		closed   bool
		revision *uint64
	}{
		{Added(settings.AddCommand{}), "add", false, false, nil},
		{Checked(settings.CheckCommand{}), "check", false, false, nil},
		{Bound(settings.BindCommand{}), "bind", false, false, nil},
		{Verified(settings.VerifyCommand{}, &revision), "verify", false, false, &revision},
		{Withdrawn(nil, true), "drift", true, true, nil},
		{Withdrawn(nil, false), "drift", true, false, nil},
		{Uncertain("w"), "uncertain", false, false, nil},
	} {
		c := row.change
		if c.Kind != row.kind || !c.Formed() || c.Rule == nil || c.SkipUnchanged != row.skip || c.Closed != row.closed ||
			c.Revision != row.revision || c.Recordable() {
			t.Errorf("%s: %+v", row.kind, c)
		}
	}
}
