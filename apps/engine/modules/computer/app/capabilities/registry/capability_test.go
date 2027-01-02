package registry

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestOnlyKnownClientsOpenTools(t *testing.T) {
	session := capabilityport.ToolSession{Member: &engine{}}
	for _, tc := range []struct {
		caller identity.Client
		source string
	}{{identity.ChatGPT, "ChatGPT"}, {identity.ClaudeLocal, "Claude"}, {"unknown", ""}, {"", ""}} {
		journal := &log{}
		tools, err := New(Deps{
			Client: tc.caller,
			Logs:   recorder{log: journal},
		}).Open(t.Context(), session)
		if tc.source == "" {
			if !errors.Is(err, errClient) || tools != nil || len(journal.begun) != 0 {
				t.Fatal("unidentified connection opened")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		r := tools.Registry.(*connection)
		call := attempt{
			registry: r,
			tool:     r.tools["computer_workspace_list"],
			input:    document.New(),
		}
		if got := call.recorded().Source; got != tc.source {
			t.Fatal(got)
		}
		tools.Settle(t.Context())
	}
}
