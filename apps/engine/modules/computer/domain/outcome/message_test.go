package outcome

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
)

// The owner is sent to the Commands setting only where that setting is what
// keeps the tool from working.
func TestUnofferedNamesTheSettingOnlyWhereItDecides(t *testing.T) {
	const setting = "ask the owner, who sets Commands"
	asks := map[string]map[authority.Commands]bool{
		"computer_shell_cancel": {
			authority.NoCommands:           true,
			authority.VerificationCommands: true,
			authority.WorkspaceCommands:    false,
			authority.FullCommands:         false,
		},
		"computer_shell_list": {
			authority.NoCommands:           true,
			authority.VerificationCommands: true,
			authority.WorkspaceCommands:    true,
			authority.FullCommands:         false,
		},
		"coding_task_create": {
			authority.NoCommands:        false,
			authority.WorkspaceCommands: false,
			authority.FullCommands:      false,
		},
		"coding_task_list": {
			authority.NoCommands:        false,
			authority.WorkspaceCommands: false,
			authority.FullCommands:      false,
		},
		"computer_workspace_write": {authority.NoCommands: false, authority.FullCommands: false},
	}
	for _, tool := range catalogue.All() {
		for level, want := range asks[tool.Name] {
			if got := Unoffered(tool, catalogue.Offer{Commands: level}); strings.Contains(got, setting) != want {
				t.Error(tool.Name, level, got)
			}
			withheld := Unoffered(tool, catalogue.Offer{
				Commands:     level,
				ShellRefusal: "executable_integrity",
			})
			if strings.Contains(withheld, setting) || strings.Contains(withheld, "Commands are off") {
				t.Error("withheld", tool.Name, level, withheld)
			}
		}
	}
}

// Every read that looks back at an effect says that it tells nothing of it.
func TestUnofferedLookBack(t *testing.T) {
	seen := 0
	for _, tool := range catalogue.All() {
		got := Unoffered(tool, catalogue.Offer{})
		back, looks := readsBack[tool.Name]
		if looks {
			seen++
			if !strings.HasPrefix(got, "This says nothing about "+back.subject+". Nothing was read. ") || !strings.HasSuffix(got, back.never) {
				t.Error(tool.Name, got)
			}
		} else if strings.HasPrefix(got, "Nothing was done. ") != tool.Kind.Effect() {
			t.Error(tool.Name, got)
		}
	}
	if seen != len(readsBack) {
		t.Errorf("%d of %d", seen, len(readsBack))
	}
}

func TestWithheld(t *testing.T) {
	if got := Withheld(""); got != StartsOff {
		t.Error(got)
	}
	if got := Withheld("executable_integrity"); !strings.HasPrefix(got, "Nothing started. Commands are on but unavailable right now because ") || strings.Contains(got, "are off") {
		t.Error(got)
	}
}
