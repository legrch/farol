package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestChoicesWithoutAGrantOrAnOwner(t *testing.T) {
	c := compose(&approvalGate{})
	d := withClaude(t, authority.WorkspaceCommands)
	if c.choices(d) == nil {
		t.Fatal("no choices of an enabled grant")
	}
	if c.choices(nil) != nil || c.choices(verified(t)) != nil || c.choices(d.With("connectors.claude.enabled", false)) != nil {
		t.Fatal("choices without a grant")
	}
	c.deps.Owner = ""
	if c.choices(d) != nil {
		t.Fatal("choices without an owner")
	}
}

func TestChoicesSame(t *testing.T) {
	c := compose(&approvalGate{})
	d := withClaude(t, authority.WorkspaceCommands)
	if !c.choices(d).same(c.choices(d)) || c.choices(d).same(c.choices(withClaude(t, authority.NoCommands))) || c.choices(d).same(nil) {
		t.Fatal("choices compare wrongly")
	}
}
