package operation

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
)

func TestCancelledReadReturnsNoOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	held := new(unused)
	svc, err := chatoperation.New(chatoperation.Dependencies{
		Gate: gate.New(), Records: held, Lease: held, Clock: held, Log: held,
		SaveObservation: func(context.Context, peer.Observation) error { t.Fatal("unexpected observation"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	var parts chatsaved.Dependencies
	ConnectConversation(&parts, svc)
	records := parts.Shared
	if got, found, err := records.Read(ctx); err != chatoperation.ErrUnavailable || found || !reflect.DeepEqual(got, operation.Record{}) {
		t.Fatal(got, found, err)
	}
}

// A cancelled query must stop before any journal IO.
type unused struct {
	repo.Operations
	client.Lease
	client.Clock
	client.Log
}
