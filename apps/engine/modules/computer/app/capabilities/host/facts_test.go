package host

import (
	"context"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestBeforeTheFirstPushEveryAnswerIsTheCarefulOne(t *testing.T) {
	c := New(confirmed{})
	careful := host.Facts{
		Closed:      true,
		Configuring: true,
		Task:        true,
	}
	if got := c.Facts(); !reflect.DeepEqual(got, careful) {
		t.Fatalf("%+v", got)
	}
	if entered := c.Enter("one", host.ChatTask); entered != host.Closed {
		t.Fatal(entered)
	}
	if release := c.Quiet(); release != nil {
		t.Fatal("quiet over an unknown desktop")
	}
	// A counter of zero is a first push too.
	if !c.Push(0, host.Snapshot{}) || c.Facts().Closed {
		t.Fatal(c.Facts())
	}
}

func TestEveryOwnerReadsTheSameFacts(t *testing.T) {
	c := New(confirmed{})
	if got := c.Facts(); !got.Closed || !got.Configuring || got.Fresh {
		t.Fatal("not careful before the first push")
	}
	if _, err := c.Resources(context.Background()); err == nil {
		t.Fatal("resources before the first push")
	}
	if release := c.Quiet(); release != nil {
		t.Fatal("quiet before the first push")
	}
	c.Push(1, host.Snapshot{Fresh: true,
		Resources: &host.Resources{
			Executable: "/app/run",
			Directory:  "/app/code",
		}})
	if got := c.Facts(); got.Closed || got.Configuring || !got.Fresh {
		t.Fatal("not the pushed facts")
	}
	if named, err := c.Resources(context.Background()); err != nil || named != (clientport.TunnelResources{
		Executable: "/app/run",
		Directory:  "/app/code",
	}) {
		t.Fatal(named, err)
	}
	release := c.Quiet()
	if release == nil {
		t.Fatal("not quiet")
	}
	release()
	c.Enter("one", host.CodexTask)
	if got := c.Facts(); got.Closed || !got.Task {
		t.Fatalf("%+v", got)
	}
	c.Leave("one")
	c.Push(2, host.Snapshot{Quit: true})
	if release := c.Quiet(); release != nil {
		t.Fatal("a drain after Quit")
	}
}

func TestWhatTheTunnelClientIsGivenIsKnownOnceItWasPushed(t *testing.T) {
	c := New(confirmed{})
	if _, _, known := c.Facts().Directories(); known || c.Facts().Shipped() != nil || c.Facts().Runtime() != "" {
		t.Fatal("known before the first push")
	}
	// One of the two folders is not enough.
	c.Push(1, host.Snapshot{Resources: &host.Resources{
		Executable: "/run",
		Directory:  "/code",
		Home:       "/home",
	}})
	if _, _, known := c.Facts().Directories(); known {
		t.Fatal("known without a temporary folder")
	}
	carried := &tunnel.Executable{
		Path:   "/client",
		SHA256: "digest",
	}
	c.Push(2, host.Snapshot{Resources: &host.Resources{
		Executable: "/run",
		Directory:  "/code",
		Home:       "/home",
		Temp:       "/temp",
		Client:     carried,
		Runtime:    "installed",
	}})
	carried.Path = "/moved"
	facts := c.Facts()
	home, temp, known := facts.Directories()
	if !known || home != "/home" || temp != "/temp" || *facts.Shipped() != (tunnel.Executable{
		Path:   "/client",
		SHA256: "digest",
	}) || facts.Runtime() != "installed" {
		t.Fatal(home, temp, known, facts.Shipped(), facts.Runtime())
	}
}
