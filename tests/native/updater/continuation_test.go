//go:build darwin

package updater

import (
	"bytes"
	"context"
	"strings"
	"testing"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
)

// The continuation is the desktop's answer to the ready ACK alone. This table
// pins that decision without a child process: a valid refused frame is a real
// terminal answer, and writing a continuation after it races the helper's pipe
// closure.
func TestClosedHelperShouldContinueOnlyAfterTheExactReadyFrame(t *testing.T) {
	requestBytes := closedHelperJSON(t, closedHelperRequestFixture())
	ready := closedHelperReadyFrame(t, requestBytes)
	refused := wantRefusedFrame(t, requestBytes, "app_missing")

	other := closedHelperRequestFixture()
	other["operationId"] = strings.Repeat("2", 32)
	wrongOperation := closedHelperReadyFrame(t, closedHelperJSON(t, other))
	if bytes.Equal(ready, wrongOperation) {
		t.Fatal("fixture does not distinguish operation IDs")
	}

	cases := []struct {
		name string
		ack  []byte
		want bool
	}{
		{"exact ready frame", ready, true},
		{"exact refused frame", refused, false},
		{"empty", nil, false},
		{"malformed", []byte(`{"schema":`), false},
		{"oversized", bytes.Repeat([]byte("x"), 4097), false},
		{"ready frame with trailing byte", append(append([]byte(nil), ready...), '\n'), false},
		{"ready frame for another operation", wrongOperation, false},
		{"wrong kind", bytes.Replace(ready, []byte(protocolapp.ClosedPredecessorReady), []byte(protocolapp.Refused), 1), false},
	}
	ctx := t.Context()
	bound, err := protocolapp.Bind(ctx, requestBytes, inputapp.NewRequests(inputnative.JSONDecoder{}), protocolapp.Codecs{Protocol: protocolnative.JSONCodec{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		result, err := bound.ConfirmClosed(ctx, protocolapp.ConfirmClosedQuery{Frame: c.ack})
		if c.want {
			if err != nil || result == nil {
				t.Fatalf("%s: no bound continuation: %v", c.name, err)
			}
			if _, err := bound.ValidateContinuation(ctx, protocolapp.ValidateContinuationQuery{Frame: result.Continuation}); err != nil {
				t.Fatal(err)
			}
		} else if err == nil || result != nil {
			t.Fatalf("%s: issued continuation", c.name)
		}
		if got := closedHelperShouldContinue(requestBytes, c.ack); got != c.want {
			t.Errorf("%s: continue = %v, want %v", c.name, got, c.want)
		}
	}
	if closedHelperShouldContinue([]byte(`not a request`), ready) {
		t.Error("an unbindable request released the helper")
	}
}

func closedHelperReadyFrame(t *testing.T, requestBytes []byte) []byte {
	t.Helper()
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), requestBytes)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := protocol.BuildHandoff(context.Background(), protocolapp.ClosedPredecessorReady, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ready
}
