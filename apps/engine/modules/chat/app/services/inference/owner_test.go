package inference_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inference"
	domaininference "github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

func TestOwnersOpenTheServiceOverTheGivenPortsOnce(t *testing.T) {
	// A refused composition is a nil owner, never a typed nil an adapter calls.
	if owner, err := (inference.Owners{}).Open(capability.InferenceOptions{}); owner != nil || err != domaininference.Invalid {
		t.Fatalf("empty options opened %v, %v", owner, err)
	}
	f := newFixture(t)
	without := capability.InferenceOptions{Clock: f.c, Deadline: controlledDeadline{}, Digester: intent.SHA256{}, Credentials: f.credentials, Transport: f.transport, Authority: f.a, Ledger: f.ledger, Publication: f.publication}
	if owner, err := (inference.Owners{}).Open(without); owner != nil || err != domaininference.Invalid {
		t.Fatalf("opened without an intent encoding: %v, %v", owner, err)
	}
	owner, err := (inference.Owners{}).Open(capability.InferenceOptions{Clock: f.c, Deadline: controlledDeadline{}, Digester: intent.SHA256{}, Intents: codec.Inference{}, Credentials: f.credentials, Transport: f.transport, Authority: f.a, Ledger: f.ledger, Publication: f.publication})
	if err != nil || owner == nil {
		t.Fatal(err)
	}
	got, err := owner.Infer(context.Background(), f.binding, f.input)
	if err != nil || got.State != domaininference.Completed || got.Text != "Controlled summary." || f.transport.calls != 1 || f.publication.calls != 1 {
		t.Fatalf("owner outcome %+v, %v", got, err)
	}
	// The refusal of a consumed operation keeps its outcome and sends nothing.
	if again, err := owner.Infer(context.Background(), f.binding, f.input); err != nil || again.Code != domaininference.AlreadyReserved || f.transport.calls != 1 {
		t.Fatalf("replayed operation %+v, %v", again, err)
	}
}
