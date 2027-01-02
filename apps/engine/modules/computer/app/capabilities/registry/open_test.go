package registry

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestAnUnusableEngineIsRefused(t *testing.T) {
	for _, test := range []struct {
		capabilities []string
		want         error
	}{
		{[]string{"computer.process.start"}, domain.ErrProcesses},
		{[]string{"task.handoff.create"}, domain.ErrTasks},
	} {
		launch := clientport.MemberLaunch{}
		opened := capabilityport.ToolSession{
			Launch: launch,
			Member: &engine{capabilities: test.capabilities},
		}
		if r, _, err := New(Deps{}).Open(context.Background(), opened); !errors.Is(err, test.want) || r != nil {
			t.Errorf("%v: %v", test.capabilities, err)
		}
	}
}

func TestOnlyKnownClientsOpenTools(t *testing.T) {
	session := capabilityport.ToolSession{Member: &engine{}}
	for _, tc := range []struct {
		caller identity.Client
		source string
	}{{identity.ChatGPT, "ChatGPT"}, {identity.ClaudeLocal, "Claude"}, {"unknown", ""}, {"", ""}} {
		journal := &log{}
		tools, closeLog, err := New(Deps{
			Client: tc.caller,
			Logs:   recorder{log: journal},
		}).Open(t.Context(), session)
		if tc.source == "" {
			if !errors.Is(err, errClient) || tools != nil || closeLog != nil || len(journal.begun) != 0 {
				t.Fatal("unidentified connection opened")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		r := tools.(*connection)
		call := attempt{
			registry: r,
			tool:     r.tools["computer_workspace_list"],
			input:    document.New(),
		}
		if got := call.recorded().Source; got != tc.source {
			t.Fatal(got)
		}
		closeLog(t.Context())
	}
}
