package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

func TestStatusReportsTheInterruptedCommand(t *testing.T) {
	for interrupted, data := range map[bool]string{
		true:  `{"interruptedCommand":true}`,
		false: `{"interruptedCommand":false}`,
	} {
		handle := served(t, &owner{interrupted: interrupted})["core.fresh.status"].Handle
		out, err := handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != data {
			t.Fatal(out, err)
		}
		for _, request := range []envelope.Request{{
			OperationID: "operation",
			Body:        []byte(`{}`),
		}, {Body: []byte(`{"extra":true}`)}} {
			out, err = handle(context.Background(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal("status admitted", out, err)
			}
		}
	}
}

func TestAStatusThatCannotBeReadIsUnknown(t *testing.T) {
	out, err := served(t, &owner{err: errors.New("lost")})["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	if out != nil || err == nil {
		t.Fatal(out, err)
	}
}
