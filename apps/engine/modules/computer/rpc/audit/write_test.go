package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

// The identifier a writer sends for a row whose workspace it can no longer name.
func TestAnEmptyWorkspaceIdentifierNamesNoWorkspace(t *testing.T) {
	store := &memory{}
	log := openedWith(t, composed(store))
	host := log.Host()
	call(t, host, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Docs"}]}`)
	status, _, got := call(t, host, "operation.log.append", `{"writer":"`+writer+`","entries":[{"workspaceId":"","event":`+entry+`}]}`)
	if status != "ok" || text(got) != `{"entries":["kept"],"saved":true}` {
		t.Fatal(status, text(got))
	}
	if target := store.entries[0].Target; target.Workspace == nil || *target.Workspace == "Docs" || target.WorkspaceIdentity != nil {
		t.Fatalf("%+v", target)
	}
}

// A writer that sends its last rows and goes: they are written all the same.
func TestAWriteIsMadeThoughItsCallerHasLeft(t *testing.T) {
	store := &memory{}
	log := openedWith(t, composed(store))
	gone, leave := context.WithCancel(t.Context())
	leave()
	for _, methods := range []map[string]envelope.Method{log.Host(), log.Socket(envelope.Method{})} {
		_, err := methods["operation.log.append"].Handle(gone, envelope.Request{Body: []byte(`{"writer":"` + writer + `","entries":[{"event":` + entry + `}]}`)})
		if err != nil {
			t.Fatal(err)
		}
	}
	log.Close()
	if len(store.entries) != 2 {
		t.Fatal(len(store.entries))
	}
}
