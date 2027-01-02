//go:build darwin || linux

package child

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestAConnectorIsAskedForAsTheDesktopDoes(t *testing.T) {
	facts := clientport.HostFacts{
		Home: "/home",
		Tunnel: &tunnel.Executable{
			Path:   "/client",
			SHA256: strings.Repeat("a", 64),
		},
	}
	engine, said := connected(t, "serving", facts)
	ctx := within(t)
	if err := engine.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	facts.Tunnel, facts.Quitting = nil, true
	if err := engine.Tell(ctx, facts); err != nil {
		t.Fatal(err)
	}
	if err := engine.Disconnect(ctx, time.UnixMilli(1_700_000_000_123)); err != nil {
		t.Fatal(err)
	}
	engine.CloseInput()
	exit(t, engine)
	asked := strings.Split(strings.TrimSuffix(said.String(), "\n"), "\n")[3:]
	directory, _ := json.Marshal(filepath.Dir(os.Args[0]))
	executable, _ := json.Marshal(os.Args[0])
	temp, _ := json.Marshal(filepath.Clean(os.TempDir()))
	paths := fmt.Sprintf(`"resources":{"executable":%s,"directory":%s,"home":"/home","temp":%s`, executable, directory, temp)
	clientField := `,"client":{"path":"/client","sha256":"` + strings.Repeat("a", 64) + `"}}`
	want := []struct {
		method string
		body   string
	}{
		{"task.registry.open", `{}`},
		{"task.context.recover", `{}`},
		{"computer.settings.document.publish", `{}`},
		{"computer.custody.settle", `{}`},
		{"computer.desktop.facts", `{"counter":"1","quit":false,"configuring":false,"fresh":true,` + paths + clientField + `}`},
		{"computer.connector.start", `{"kind":"launch"}`},
		{"computer.desktop.facts", `{"counter":"2","quit":true,"configuring":false,"fresh":true,` + paths + `}}`},
		{"computer.connector.stop", `{"kind":"quit","deadlineMillis":"1700000000123"}`},
	}
	if len(asked) != len(want) {
		t.Fatal(asked)
	}
	for index, one := range want {
		method, body, _ := strings.Cut(strings.TrimPrefix(asked[index], "asked "), " ")
		if method != one.method || !sameJSON(t, body, one.body) {
			t.Errorf("%s\n%s\n%s", method, body, one.body)
		}
	}
}

// Facts that the engine passed over leave its admission as it was.
func TestFactsThatAreNotTakenFail(t *testing.T) {
	engine, _ := start(t, "stale")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tell(within(t), clientport.HostFacts{Home: "/home"}); err == nil || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestAnUndrainedCloseFails(t *testing.T) {
	engine, _ := start(t, "held")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	if engine.Drain(within(t)) == nil {
		t.Fatal("an engine that is not drained was taken as closed")
	}
}
