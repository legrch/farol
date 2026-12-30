package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAnUnusableEngineIsRefused(t *testing.T) {
	for _, test := range []struct {
		capabilities []string
		codex        *connector.CodexRead
		want         error
	}{
		{[]string{"computer.process.start"}, nil, catalogue.ErrProcesses},
		{nil, selected(), catalogue.ErrCodex},
		{[]string{"task.codex.selected.read"}, &connector.CodexRead{Binding: connector.CodexBinding{Provider: "codex", HostID: "codex", ProfileID: "other"}}, catalogue.ErrCodex},
	} {
		launch := client.MemberLaunch{Opened: connector.Opened{CodexRead: test.codex}}
		opened := capability.ToolSession{Launch: launch, Member: &engine{capabilities: test.capabilities}}
		if r, _, err := New(Dependencies{}).Open(context.Background(), opened); !errors.Is(err, test.want) || r != nil {
			t.Errorf("%v: %v", test.capabilities, err)
		}
	}
}
