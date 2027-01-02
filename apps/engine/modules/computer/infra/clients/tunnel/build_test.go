//go:build unix

package tunnel

import (
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestBuildConfiguresTheOwnerOfTheNamedHost(t *testing.T) {
	if owner, err := (Factory{}).Build(clientport.BuildParams{}); owner != nil || err == nil {
		t.Fatal("a host that names nothing has no owner", owner, err)
	}
	self, err := Executable()
	if err != nil {
		t.Fatal(err)
	}
	host := tunnel.Host{
		Root: t.TempDir(),
		Home: t.TempDir(),
		Temp: t.TempDir(),
	}
	owner, err := (Factory{}).Build(clientport.BuildParams{Host: host})
	if err != nil {
		t.Fatal(err)
	}
	config := owner.(*Client).config
	if config.Root != host.Root || config.Home != host.Home || config.Temp != host.Temp || !slices.Equal(config.Anchor, []string{self, AnchorCommand}) {
		t.Fatalf("%+v", config)
	}
}
