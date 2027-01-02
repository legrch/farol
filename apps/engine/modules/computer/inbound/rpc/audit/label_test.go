package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestTheSocketReadsNamesAndNeverTellsThem(t *testing.T) {
	store := &memory{}
	log := openedWith(t, composed(store))
	names := `{"workspaces":[{"id":"ws","label":"Docs"}]}`
	if status, _, _ := call(t, log.Host(), "operation.log.labels", names); status != "ok" {
		t.Fatal(status)
	}
	socket := log.SocketFor(identity.ChatGPT, nil)
	for _, told := range []string{`{"workspaces":[{"id":"ws","label":"Other"}]}`, `{"workspaces":[]}`} {
		if status, code, _ := call(t, socket, "operation.log.labels", told); status != "refused" || code != "invalid_ingress_request" {
			t.Fatal(told, status, code)
		}
	}
	_, _, got := call(t, socket, "operation.log.labels", `{}`)
	if text(got) != `{"saved":true,"workspaces":[{"id":"ws","label":"Docs"}]}` {
		t.Fatal(text(got))
	}
}
