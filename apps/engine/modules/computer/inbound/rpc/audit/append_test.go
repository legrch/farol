package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/pkg/envelope"
)

func TestAppendChecksTheSourceAgainstTheSlot(t *testing.T) {
	for _, tc := range []struct {
		slot   identity.Client
		name   string
		answer string
	}{
		{identity.ChatGPT, "ChatGPT", "kept"},
		{identity.ClaudeLocal, "Claude", "kept"},
		{identity.ChatGPT, "Claude", "refused"},
		{identity.ClaudeLocal, "ChatGPT", "refused"},
		{identity.ClaudeLocal, "You", "refused"},
		{"", "ChatGPT", "refused"},
	} {
		store := &memory{}
		log := openedWith(t, composed(store))
		event := strings.Replace(entry, "You", tc.name, 1)
		_, _, got := call(t, log.SocketFor(tc.slot, nil), "operation.log.append", `{"writer":"`+writer+`","entries":[{"event":`+event+`}]}`)
		log.Close()
		if text(got["entries"]) != `["`+tc.answer+`"]` || (len(store.entries) == 1) != (tc.answer == "kept") {
			t.Fatal(tc, got, store.entries)
		}
	}
}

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
	for _, methods := range []map[string]envelope.Method{log.Host(), log.SocketFor(identity.ChatGPT, nil)} {
		_, err := methods["operation.log.append"].Handle(gone, envelope.Request{Body: []byte(`{"writer":"` + writer + `","entries":[{"event":` + strings.Replace(entry, "You", "ChatGPT", 1) + `}]}`)})
		if err != nil {
			t.Fatal(err)
		}
	}
	log.Close()
	if len(store.entries) != 2 {
		t.Fatal(len(store.entries))
	}
}
