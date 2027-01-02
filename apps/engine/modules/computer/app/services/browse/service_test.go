package browse

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Only the renewal knows whether the root is unknown, so it is asked for a call
// that has ended too, and its answer stands.
func TestSettingsAskTheRenewalOfAnEndedCall(t *testing.T) {
	p := &settingsProbe{
		fixture: newFixture(),
		renew:   errors.New("unknown"),
	}
	ended, end := context.WithCancel(context.Background())
	end()
	if out, err := p.settings().ListFolder(ended, ListFolderCommand{
		WorkspaceID:  "work",
		RelativePath: ".",
	}); out != nil || err != p.renew || !slices.Equal(p.calls, []string{"renew"}) {
		t.Fatal(out, err, p.calls)
	}
}
