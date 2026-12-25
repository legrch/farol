package check

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The messages recorded from the desktop app's own text, before Go wrote them.
func TestAMessageIsTheRecordedOne(t *testing.T) {
	data, err := os.ReadFile("../../../../../../tests/fixtures/chatgpt-prompt-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Check []struct {
			Test                       Kind
			AppName, OperationID, Text string
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases.Check) != 4 {
		t.Fatal(len(cases.Check), err)
	}
	for _, row := range cases.Check {
		if got := Message(row.Test, row.AppName, row.OperationID); got != row.Text || !row.Test.Valid() {
			t.Errorf("got %q, want %q", got, row.Text)
		}
	}
}

// What the owner is protected by: the check makes one new file of its own, never
// a second effect after one that is not known, and the connection test none.
func TestADeepCheckIsBoundedAndAConnectionTestTouchesNoFile(t *testing.T) {
	deep := Message(Deep, "Farol", "id")
	for _, rule := range []string{
		"farol-deep-test-id.txt", "expectedSha256: null (create-only)",
		"Do not list or read that nonexistent test path before creating it",
		"Never clean up after an unknown effect", "Treat cleanup as a separate case",
		"write:true and pinned /bin/rm", "do not use globs or recursive removal", "not an atomic compare-and-delete",
	} {
		if !strings.Contains(deep, rule) {
			t.Error(rule)
		}
	}
	connection := Message(Connection, "Farol", "id")
	if !strings.Contains(connection, "do not read or change files") || strings.Contains(connection, "computer_workspace_write") {
		t.Error(connection)
	}
}

func TestThereAreTwoKinds(t *testing.T) {
	for _, kind := range []Kind{"", "deep ", "attachment"} {
		if kind.Valid() {
			t.Error(kind)
		}
	}
}
