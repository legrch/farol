//go:build darwin || linux

package child

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestTheEngineIsStartedAndAskedAsTheDesktopDoes(t *testing.T) {
	engine, said := start(t, "serving")
	ctx := within(t)
	identity, err := engine.Greet(ctx)
	if err != nil || identity != (client.EngineIdentity{ProfileID: "p", BuildID: build}) {
		t.Fatal(identity, err)
	}
	if err := engine.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := engine.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	engine.CloseInput()
	if left := exit(t, engine); left != (client.EngineExit{}) {
		t.Fatal(left, said)
	}
	lines := strings.Split(strings.TrimSuffix(said.String(), "\n"), "\n")
	args := strings.Fields(lines[0])[1:]
	for index, prefix := range []string{"serve", "--startup-mode=fresh", "--host-lifetime=", "--child-launch=", "--state-directory=/state", "--owner=owner-desktop", "--home=/home"} {
		if !strings.HasPrefix(args[index], prefix) {
			t.Fatal(args)
		}
	}
	if len(args) != 7 || args[2][len("--host-lifetime="):] == args[3][len("--child-launch="):] {
		t.Fatal(args)
	}
	if lines[1] != "group true certificates false" {
		t.Fatal(lines[1])
	}
	asked := []string{}
	for _, line := range lines[2:] {
		asked = append(asked, strings.Fields(line)[1])
	}
	if !slices.Equal(asked, []string{"core.handshake", "operation.log.flush", "core.fresh.close"}) ||
		!strings.Contains(lines[2], `"profileId":"unstated"`) || !strings.Contains(lines[3], `"closing":true`) {
		t.Fatal(lines)
	}
}

func TestAConnectorIsAskedForAsTheDesktopDoes(t *testing.T) {
	facts := client.HostFacts{Home: "/home", Tunnel: &tunnel.Executable{Path: "/client", SHA256: strings.Repeat("a", 64)}}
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
	want := []struct{ method, body string }{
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
	if err := engine.Tell(within(t), client.HostFacts{Home: "/home"}); err == nil || failure.Of(err) != failure.Unknown {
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
