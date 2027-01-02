package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The text is what the desktop's taskSettingsFacts wrote for this document.
func TestTaskFacts(t *testing.T) {
	saved, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"status":"parsed","tasks":null,"nativeHosts":{"generation":"1","route":null,"host":null},` +
		`"computer":{"computerId":"00000000-0000-4000-8000-000000000001","generation":"1","workspaces":[]},` +
		`"setup":{"verified":null,"reachable":"unknown","outcomeUnknown":false}}`
	if got := string(document.Compact(TaskFacts(saved))); got != want {
		t.Fatalf("facts:\n%s", got)
	}
	folder := document.New(document.Pair{
		Key:   "workspaceId",
		Value: "w",
	}, document.Pair{
		Key:   "root",
		Value: "/r",
	},
		document.Pair{
			Key:   "label",
			Value: "not told",
		}, document.Pair{
			Key:   "access",
			Value: "read",
		},
		document.Pair{
			Key:   "excludedPaths",
			Value: []any{},
		})
	got := string(document.Compact(TaskFacts(saved.With("computer.workspaces", []any{folder})).Get("computer.workspaces")))
	if got != `[{"workspaceId":"w","root":"/r","access":"read","rootIdentity":null,"gitMetadata":null,"excludedPaths":[],"gitHistoryApproved":null}]` {
		t.Fatalf("folders: %s", got)
	}
}
