package session

import (
	"context"
	"testing"

	"github.com/legrch/farol/transport/desktop"
)

func TestStatusReportsTheInterruptedCommand(t *testing.T) {
	for interrupted, data := range map[bool]string{true: `{"interruptedCommand":true}`, false: `{"interruptedCommand":false}`} {
		handle := Methods(&closer{}, interrupted)["core.fresh.status"].Handle
		out, err := handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
		if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != data {
			t.Fatal(out, err)
		}
		for _, request := range []desktop.Request{{OperationID: "operation", Body: []byte(`{}`)}, {Body: []byte(`{"extra":true}`)}} {
			out, err = handle(context.Background(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal("status admitted", out, err)
			}
		}
	}
}
