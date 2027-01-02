package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestConnectionRequiresProofForLegacyRecords(t *testing.T) {
	for _, tc := range []struct {
		stored  string
		current string
		want    bool
	}{
		{"", string(identity.ChatGPT), false}, {string(identity.ChatGPT), string(identity.ChatGPT), false}, {"", "other", false}, {"", "", false},
		{"other", "other", true}, {string(identity.ChatGPT), "other", false}, {"other", string(identity.ChatGPT), false},
		{"invalid id", "invalid id", false},
	} {
		if (ConnectorScope{
			Host:         connector.Host{Client: identity.ChatGPT},
			ConnectionID: tc.stored,
		}).BelongsTo(tc.current) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestLegacyConnectionOnlyNamesTheOriginalClient(t *testing.T) {
	host := connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		ConnectorGeneration: 7,
	}
	other := host
	other.Client = identity.ClaudeLocal
	scope := ConnectorScope{
		Host:         host,
		ConnectionID: string(identity.ChatGPT),
	}
	if !scope.BelongsTo(host.ConnectionID()) || scope.BelongsTo(other.ConnectionID()) {
		t.Fatal("legacy connection crossed clients")
	}
	scope.Host = other
	if scope.BelongsTo(other.ConnectionID()) || scope.BelongsTo(host.ConnectionID()) {
		t.Fatal("a legacy label was rebound")
	}
	scope.ConnectionID = ""
	if scope.BelongsTo(other.ConnectionID()) {
		t.Fatal("a local Claude record without a connection was accepted")
	}
	scope.ConnectionID = other.ConnectionID()
	if !scope.BelongsTo(other.ConnectionID()) {
		t.Fatal("a local Claude lost its own record")
	}
}
