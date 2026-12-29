package run

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/fake"
)

// launches records what the host says about the engine it asks for.
type launches struct {
	*scripted
	said []client.EngineLaunch
}

func TestTheLaunchCarriesTheBoundDiagnostics(t *testing.T) {
	engine, diagnostics := &launches{scripted: newScripted()}, &bytes.Buffer{}
	service := New(Dependencies{Engines: engine, Timers: &fake.Timers{}})
	if _, err := For(service, diagnostics).Start(context.Background(), StartCommand{StateDirectory: "/state", Home: "/home"}); err != nil {
		t.Fatal(err)
	}
	want := client.EngineLaunch{StateDirectory: "/state", Home: "/home", Diagnostics: diagnostics}
	if len(engine.said) != 1 || engine.said[0] != want {
		t.Fatal(engine.said)
	}
}
