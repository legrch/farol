package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestTheIndexKeepsItsKeyOrder(t *testing.T) {
	labels := []audit.Label{{
		WorkspaceID: "b",
		Label:       "1",
	}, {
		WorkspaceID: "10",
		Label:       "<x>",
	}, {
		WorkspaceID: "b",
		Label:       "2",
	}, {
		WorkspaceID: "2",
		Label:       "3",
	}, {
		WorkspaceID: "01",
		Label:       "4",
	}}
	want := `{"2":"3","10":"<x>","b":"2","01":"4"}`
	if got := string(encodeLabels(labels)); got != want {
		t.Fatal(got)
	}
	if got := decodeLabels([]byte(`{"ws":"a","bad!":"x","n":5}`)); len(got) != 2 || got[0].Label != "[unrepresentable]" || got[1].Label != "a" {
		t.Fatal(got)
	}
	if decodeLabels([]byte(`[]`)) != nil || decodeLabels([]byte(`{`)) != nil {
		t.Fatal("read a damaged index")
	}
}
