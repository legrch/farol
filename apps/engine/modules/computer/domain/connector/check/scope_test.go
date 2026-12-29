package check

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func testDigest(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func testScope(mode Mode) Scope {
	s := Scope{Mode: mode, ScopeDigest: testDigest("scope"), BuildID: testDigest("build"), BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", TunnelID: "tunnel", AppName: "Farol Dev", WorkspaceID: "workspace", ChallengeDigest: testDigest("challenge"), Model: "temporary-instant", DocumentDigest: testDigest("document")}
	if mode == Status {
		s.CheckID = "49a0cb44-5c67-4aae-9b56-41db024507d3"
		s.AttachmentDigest = testDigest("proof")
	} else {
		s.Challenge = "challenge"
	}
	s.PromptDigest = testDigest(Prompt(s))
	return s
}

// A check scope names an endpoint by four fields; the profile is not one.
func TestScopeSameEndpointComparesBuildBackendRuntimeAndConnectorGeneration(t *testing.T) {
	s := testScope(Status)
	b := wire.Binding{BuildID: s.BuildID, ProfileID: "profile", BackendGeneration: s.BackendGeneration, RuntimeID: s.RuntimeID, ConnectorGeneration: s.ConnectorGeneration}
	if !s.SameEndpoint(b) {
		t.Fatal("exact endpoint refused")
	}
	other := b
	other.ProfileID = "other"
	if !s.SameEndpoint(other) {
		t.Fatal("the profile is not part of a check scope")
	}
	for name, change := range map[string]func(*wire.Binding){
		"build":                func(b *wire.Binding) { b.BuildID = "other" },
		"backend generation":   func(b *wire.Binding) { b.BackendGeneration = "other" },
		"runtime":              func(b *wire.Binding) { b.RuntimeID = "other" },
		"connector generation": func(b *wire.Binding) { b.ConnectorGeneration = "other" },
	} {
		changed := b
		change(&changed)
		if s.SameEndpoint(changed) {
			t.Fatal(name, "accepted")
		}
	}
}
