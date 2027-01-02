//go:build darwin || linux

package child

import (
	"slices"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestTheEngineIsStartedAndAskedAsTheDesktopDoes(t *testing.T) {
	engine, said := start(t, "serving")
	ctx := within(t)
	identity, err := engine.Greet(ctx)
	if err != nil || identity != (clientport.EngineIdentity{
		ProfileID: "p",
		BuildID:   build,
	}) {
		t.Fatal(identity, err)
	}
	if err := engine.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := engine.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	engine.CloseInput()
	if left := exit(t, engine); left != (clientport.EngineExit{}) {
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
