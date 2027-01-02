package host

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestResourcesAreCheckedAgainBeforeUse(t *testing.T) {
	named := clientport.TunnelResources{
		Executable: "/app/run",
		Directory:  "/app/code",
	}
	plain := New(confirmed{})
	plain.Push(1, host.Snapshot{Resources: &host.Resources{
		Executable: "/app/run",
		Directory:  "/app/code",
	}})
	if got, err := plain.Resources(t.Context()); err != nil || got != named {
		t.Fatal(got, err)
	}
	var moved bool
	c := New(verification(func(context.Context, string, string) error {
		if moved {
			return errors.New("changed")
		}
		return nil
	}))
	if _, err := c.Resources(t.Context()); !errors.Is(err, errResources) {
		t.Fatal(err)
	}
	c.Push(1, host.Snapshot{Resources: &host.Resources{
		Executable: "/app/run",
		Directory:  "/app/code",
	}})
	if got, err := c.Resources(t.Context()); err != nil || got != named {
		t.Fatal(got, err)
	}
	moved = true
	if got, err := c.Resources(t.Context()); !errors.Is(err, errResources) || got != (clientport.TunnelResources{}) {
		t.Fatal(got, err)
	}
}

func TestFactsAnswerWhileResourcesAreChecked(t *testing.T) {
	var c *Capability
	c = New(verification(func(_ context.Context, directory, executable string) error {
		if directory != "/app/code" || executable != "/app/run" {
			t.Fatal(directory, executable)
		}
		c.Push(2, host.Snapshot{Quit: true})
		if !c.Facts().Closed {
			t.Error("not closed")
		}
		return nil
	}))
	c.Push(1, host.Snapshot{Resources: &host.Resources{
		Executable: "/app/run",
		Directory:  "/app/code",
	}})
	if _, err := c.Resources(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type confirmed struct{}

func (confirmed) Verify(context.Context, clientport.VerifyBundleParams) error {
	return nil
}

type verification func(context.Context, string, string) error

func (v verification) Verify(ctx context.Context, p clientport.VerifyBundleParams) error {
	return v(ctx, p.Directory, p.Executable)
}
