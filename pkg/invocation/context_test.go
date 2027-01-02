package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Ended is said only of a call whose method did not begin. After that no end of
// the call is a refusal, and no error asks the method again.
func TestACallThatEndsIsRefusedOnlyBeforeItsMethodBegan(t *testing.T) {
	for name, test := range map[string]struct {
		chain  func(leave func()) connect.ServerInterceptor
		answer error
		calls  int
		want   error
	}{
		"left in the queue": {
			want: errEnded,
			chain: func(leave func()) connect.ServerInterceptor {
				return around(func(_ context.Context, next func() error) error { leave(); return next() })
			},
		},
		"the queue gives up": {
			want: errEnded,
			chain: func(func()) connect.ServerInterceptor {
				return around(func(context.Context, func() error) error { return context.DeadlineExceeded })
			},
		},
		"the queue is broken": {
			want: errBroken,
			chain: func(func()) connect.ServerInterceptor {
				return around(func(context.Context, func() error) error { return errBroken })
			},
		},
		"the answer is lost": {
			calls: 1,
			want:  context.Canceled,
			chain: func(leave func()) connect.ServerInterceptor {
				return around(func(ctx context.Context, next func() error) error { _ = next(); leave(); return ctx.Err() })
			},
		},
		"the method is cancelled": {calls: 1, answer: context.Canceled, want: context.Canceled},
		"the method fails":        {calls: 1, answer: errBroken, want: errBroken},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			service := &ledger{}
			if test.answer != nil {
				service.answer = func() (*chatv1.OperationRecord, error) { return nil, test.answer }
			}
			var chain []connect.ServerInterceptor
			if test.chain != nil {
				chain = append(chain, test.chain(leave))
			}
			out, err := acknowledge.Effect(passed)(opened(t, service, chain...)).Handle(ctx, envelope.Request{
				OperationID: "operation",
				Body:        json.RawMessage(body),
			})
			if out != nil || !errors.Is(err, test.want) || service.calls != test.calls || errors.Is(err, errEnded) != (test.want == errEnded) {
				t.Error(out, err, service.calls)
			}
		})
	}
}

func TestACallerThatLeavesWhileItsRequestIsDecodedReachesNoMethod(t *testing.T) {
	spent := 0
	claim := func(string) error { spent++; return nil }
	for name, served := range map[string]Served{
		"effect": acknowledge.Effect(passed),
		"once":   acknowledge.Once(claim, "repeated", passed),
	} {
		service, caller := &ledger{}, &leaving{Context: t.Context()}
		method := opened(t, service, func(next connect.ServerFunc) connect.ServerFunc {
			return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
				return next(ctx, spec, asking{stream, &caller.decoding})
			}
		})
		out, err := served(method).Handle(caller, envelope.Request{
			OperationID: "operation",
			Body:        json.RawMessage(body),
		})
		if out != nil || !errors.Is(err, errEnded) || service.calls != 0 || !caller.left {
			t.Error(name, out, err, service.calls)
		}
	}
	if spent != 1 {
		t.Error("the operation ID is spent once", spent)
	}
}

func TestACallWithoutARefusalOfItsOwnEndsCanceled(t *testing.T) {
	call := acknowledge
	call.Ended = nil
	service, caller := &ledger{}, &leaving{Context: t.Context()}
	method := opened(t, service, func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return next(ctx, spec, asking{stream, &caller.decoding})
		}
	})
	out, err := call.Effect(passed)(method).Handle(caller, envelope.Request{
		OperationID: "operation",
		Body:        json.RawMessage(body),
	})
	if out != nil || err != context.Canceled || service.calls != 0 {
		t.Fatal(out, err, service.calls)
	}
}

// Every kind of effect names its operation to the method; a read names none.
func TestAMethodKnowsTheOperationOfItsCall(t *testing.T) {
	service := &ledger{}
	method := opened(t, service)
	for want, served := range map[string]Served{
		"one": acknowledge.Effect(passed),
		"two": acknowledge.Once(fence.New().Claim, "repeated", passed).Beside(),
		"":    acknowledge.Read(passed),
	} {
		service.operation = "unasked"
		out, err := served(method).Handle(t.Context(), envelope.Request{
			OperationID: want,
			Body:        []byte(body),
		})
		if err != nil || out.Status != "ok" || service.operation != want {
			t.Fatal(want, service.operation, out, err)
		}
	}
	if got := Operation(t.Context()); got != "" {
		t.Fatal("an operation outside a call", got)
	}
}
