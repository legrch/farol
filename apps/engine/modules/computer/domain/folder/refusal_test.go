package folder

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The tables answer what the removed TypeScript answered, code for code, as
// recorded in tests/fixtures/folder-refusal-cases.json, which is frozen.
func TestTheRefusalTablesAreTheDesktopsOwn(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/folder-refusal-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Read, Command, Mutation string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) < 30 {
		t.Fatal("rows are missing", len(table.Cases))
	}
	for _, row := range table.Cases {
		if got := Reads.Code(row.Name); got != row.Read {
			t.Errorf("read %q: %s, the desktop %s", row.Name, got, row.Read)
		}
		if got := Commands.Code(row.Name); got != row.Command {
			t.Errorf("command %q: %s, the desktop %s", row.Name, got, row.Command)
		}
		if got := Mutations.Code(row.Name); got != row.Mutation {
			t.Errorf("mutation %q: %s, the desktop %s", row.Name, got, row.Mutation)
		}
	}
}

// A code added since the desktop's tables were frozen.
func TestAnEditKeepsTheRefusalOfAReplacement(t *testing.T) {
	if got := Mutations.Code("WORKSPACE_METADATA_NOT_KEPT"); got != "WORKSPACE_METADATA_NOT_KEPT" {
		t.Fatal(got)
	}
}

func TestOnlyAKnownCauseKeepsItsCode(t *testing.T) {
	if got := Causes.Code("AUTHORITY_EXPIRED"); got != "AUTHORITY_EXPIRED" {
		t.Fatal(got)
	}
	if got := Causes.Code("/Users/someone/secret"); got != CodeReadFailed {
		t.Fatal(got)
	}
	if (&Failure{Code: CodeNotFound}).Error() != CodeNotFound {
		t.Fatal("a failure does not name its code")
	}
}

func TestOnlyAChangedFolderWithdraws(t *testing.T) {
	for code, want := range map[string]bool{
		CodeRootChanged: true, CodeNotFound: true, CodePathRefused: true, CodeReadFailed: false, "": false,
	} {
		if Withdraws(code) != want {
			t.Error(code)
		}
	}
}

// Every code a failed record may hold, and what the window is answered for it.
// The window's own test reads the same file and records each answer as the
// outcome of the edit.
func TestEveryStoredRefusalHasTheRecordedAnswer(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/stored-edit-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]string
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	stored := mutation.RefusalCodes()
	if len(recorded) != len(stored) {
		t.Errorf("%d codes recorded, %d can be stored", len(recorded), len(stored))
	}
	for _, code := range stored {
		if answered := Mutations.Code(code); recorded[code] != answered {
			t.Errorf("%s is answered %s, recorded %q", code, answered, recorded[code])
		}
	}
}
