package tunnel

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAnEarlierClientIsSoughtInTheFolderBeforeTheHostIsNamed(t *testing.T) {
	var asked string
	c := New(Deps{Factory: lock(func(root string) bool { asked = root; return true })})
	c.Place("root", named{})
	if !c.Earlier() || asked != "root" {
		t.Fatal(asked)
	}
}

type lock func(string) bool

func (l lock) Held(root string) bool                                 { return l(root) }
func (lock) Build(clientport.BuildParams) (clientport.Tunnel, error) { panic("unexpected build") }
func (lock) Unowned(string) error                                    { return nil }
