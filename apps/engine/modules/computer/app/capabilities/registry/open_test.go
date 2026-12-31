package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
)

func TestAnUnusableEngineIsRefused(t *testing.T) {
	for _, test := range []struct {
		capabilities []string
		want         error
	}{
		{[]string{"computer.process.start"}, catalogue.ErrProcesses},
		{[]string{"task.handoff.create"}, catalogue.ErrTasks},
	} {
		launch := client.MemberLaunch{}
		opened := capability.ToolSession{Launch: launch, Member: &engine{capabilities: test.capabilities}}
		if r, _, err := New(Dependencies{}).Open(context.Background(), opened); !errors.Is(err, test.want) || r != nil {
			t.Errorf("%v: %v", test.capabilities, err)
		}
	}
}
