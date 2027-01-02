package intent

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestTheCallersOwnModelIsCaptured(t *testing.T) {
	account := ""
	out, err := New(&recorded{}).Resolve(ctx, ResolveRequest{
		Receipt: receipt,
		Select: func(asked string) (*Capture, error) {
			account = asked
			return &capture, nil
		},
	})
	if err != nil || out.Capture != capture || account != "key" {
		t.Fatal(out, err, account)
	}
	if captured(capture) != port || published(port) != capture {
		t.Fatal(captured(capture))
	}
}

func TestAModelThatWasNotFoundIsARefusal(t *testing.T) {
	out, err := New(&recorded{}).Resolve(ctx, ResolveRequest{
		Receipt: receipt,
		Select:  func(string) (*Capture, error) { return nil, errors.New("CHAT_MODEL_MISSING") },
	})
	if out != nil || failure.Of(err) != failure.Refused || err.Error() != "CHAT_MODEL_MISSING" {
		t.Fatal(out, err)
	}
	if out, err := New(&recorded{}).Resolve(ctx, ResolveRequest{}); out != nil || failure.Of(err) != failure.Refused {
		t.Fatal(out, err)
	}
}
