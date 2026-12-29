package check

import (
	"strings"
	"testing"
)

func TestPromptNamesOneAppAndOneTool(t *testing.T) {
	p := Prompt("Farol", "work", "challenge")
	if !strings.Contains(p, `Use the selected "Farol" app`) || !strings.Contains(p, "farol_connector_verify ONCE") || !strings.Contains(p, `"challenge"`) || !strings.Contains(p, `workspaceId "work"`) {
		t.Fatal(p)
	}
	if p = Prompt("Farol", "", "challenge"); !strings.Contains(p, "farol_connector_verify_catalogue ONCE") || !strings.Contains(p, "No workspace is configured") {
		t.Fatal(p)
	}
}
