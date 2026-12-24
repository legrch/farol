package computerroot_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/transport/desktop"
)

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct{ now time.Time }

func (c *computerClockFixture) Now() time.Time { return c.now }

func computerInvoke(t *testing.T, method desktop.Method, body any) *desktop.Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), desktop.Request{RequestID: "request", Body: data})
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		t.Fatal("missing outcome")
	}
	return out
}

// typedCalls are the calls a composed root opens on the typed contract.
func typedCalls() connectordesktop.Typed {
	typed, err := openTypedCalls()
	if err != nil {
		panic(err)
	}
	return typed
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = port.Root{Path: "/work", Device: "1", Inode: "2"}
