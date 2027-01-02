package process

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func scopes() (ConnectorScope, ReadScope, authority.Binding) {
	host := connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		BuildID:             "build",
		RuntimeID:           "runtime",
		LaunchDigest:        strings.Repeat("a", 64),
		ConnectorGeneration: 1,
	}
	started := ConnectorScope{
		ConnectionID:       "connection",
		Host:               host,
		OwnerID:            "owner",
		ComputerID:         "computer",
		CallID:             "call",
		ComputerGeneration: 4,
	}
	read := ReadScope{
		ConnectionID:       "connection",
		Host:               host,
		OwnerID:            "owner",
		ComputerID:         "computer",
		ComputerGeneration: 5,
	}
	return started, read, authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
}

func TestScopesAreBounded(t *testing.T) {
	started, read, _ := scopes()
	if !started.Valid() || !read.Valid() {
		t.Fatal("valid scope refused")
	}
	for _, invalid := range []identity.Client{"", "unknown"} {
		read.Host.Client = invalid
		started.Host.Client = invalid
		if read.Valid() || started.Valid() {
			t.Fatal("admitted an invalid client", invalid)
		}
	}
	started.Host.Client, read.Host.Client = identity.ChatGPT, identity.ChatGPT
	read.Host.ConnectorGeneration = 0
	started.CallID = strings.Repeat("c", 121)
	if started.Valid() || read.Valid() {
		t.Fatal("unbounded scope accepted")
	}
}

func TestReadableNamesWhatDiffers(t *testing.T) {
	for code, change := range map[string]func(*ReadScope, *authority.Binding){
		"":                            func(*ReadScope, *authority.Binding) {},
		"AUTHORITY_OWNER_MISMATCH":    func(_ *ReadScope, b *authority.Binding) { b.OwnerID = "other" },
		"PROCESS_RESULT_UNAVAILABLE":  func(r *ReadScope, _ *authority.Binding) { r.ConnectionID = "other" },
		"AUTHORITY_COMPUTER_MISMATCH": func(r *ReadScope, _ *authority.Binding) { r.ComputerID = "other" },
		"PROCESS_INPUT_INVALID":       func(_ *ReadScope, b *authority.Binding) { b.TurnID = "" },
	} {
		started, read, binding := scopes()
		change(&read, &binding)
		err := started.Readable(read, binding)
		var denied *domain.AuthorityFailure
		var local *domain.ProcessFailure
		got := ""
		switch {
		case errors.As(err, &denied):
			got = denied.Code
		case errors.As(err, &local):
			got = local.Code
		}
		if got != code || (err == nil) != (code == "") {
			t.Error(code, err)
		}
	}
}
