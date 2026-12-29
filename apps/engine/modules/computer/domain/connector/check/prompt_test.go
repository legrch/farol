package check

import (
	"strings"
	"testing"
)

func TestPromptIsModeExactAndNeverUsesPassiveStatusForFreshCheck(t *testing.T) {
	status := testScope(Status)
	p := Prompt(status)
	// A ChatGPT connector caches its tool schema; an older cached schema has
	// no checkId. The prompt therefore never asks the model for an argument.
	if strings.Contains(p, status.CheckID) || strings.Contains(p, "checkId") || !strings.Contains(p, "computer_connection_status ONCE with no arguments") || strings.Contains(p, "farol_connector_verify") {
		t.Fatal(p)
	}
	boot := testScope(Bootstrap)
	if p = Prompt(boot); !strings.Contains(p, "farol_connector_verify ONCE") || !strings.Contains(p, "\"challenge\"") || !strings.Contains(p, "\"workspace\"") {
		t.Fatal(p)
	}
	boot.WorkspaceID = ""
	if p = Prompt(boot); !strings.Contains(p, "farol_connector_verify_catalogue ONCE") || !strings.Contains(p, "No workspace is configured") {
		t.Fatal(p)
	}
	for _, change := range []func(*Scope){func(s *Scope) { s.Challenge = "wrong" }, func(s *Scope) { s.CheckID = "00000000-0000-4000-8000-000000000003" }, func(s *Scope) { s.DocumentDigest = "invalid" }} {
		x := testScope(Bootstrap)
		change(&x)
		if ValidScope(x) {
			t.Fatal("invalid bootstrap scope accepted", x)
		}
	}
}
