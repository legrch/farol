package host

import (
	"context"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
)

// Every field of a push reaches the owner of the facts.
func TestThePushCarriesEveryFact(t *testing.T) {
	s := serve(t)
	s.ok("computer.desktop.facts", `{"counter":"18446744073709551615","quit":false,"configuring":true,"fresh":true,`+
		`"resources":{"executable":"/run","directory":"/code","home":"/home","temp":"/temp",`+
		`"client":{"path":"/client","sha256":"`+strings.Repeat("b", 64)+`"},"runtime":"installed"}}`, `{"applied":true}`)
	held, err := s.owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil || !held.Configuring || !held.Fresh || held.Told == nil {
		t.Fatalf("%+v %v", held, err)
	}
	told := *held.Told
	if told.Executable != "/run" || told.Directory != "/code" || told.Home != "/home" || told.Temp != "/temp" || told.Runtime != "installed" ||
		told.Client == nil || told.Client.Path != "/client" || told.Client.SHA256 != strings.Repeat("b", 64) {
		t.Fatalf("%+v", told)
	}
}
