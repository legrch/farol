package invocation

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// An operation ID is spent once, before the method, and only by a call that was
// admitted. Every other failure of the claim refuses the call.
func TestAnEffectThatIsServedOnceSpendsItsID(t *testing.T) {
	service, spent := &ledger{}, []string{}
	var refusing error
	method := acknowledge.Once(func(id string) error { spent = append(spent, id); return refusing }, "repeated", passed).Beside()(opened(t, service))
	if !method.Concurrent {
		t.Fatal("not beside the other calls")
	}
	ask := func(operation, body string) *envelope.Outcome {
		t.Helper()
		out, err := method.Handle(t.Context(), envelope.Request{
			OperationID: operation,
			Body:        json.RawMessage(body),
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := ask("", body); out.Status != "refused" || len(spent) != 0 {
		t.Fatal(out, spent)
	}
	if out := ask("one", `{"other":1}`); out.Status != "refused" || len(spent) != 0 {
		t.Fatal(out, spent)
	}
	if out := ask("one", body); out.Status != "ok" || len(spent) != 1 || service.calls != 1 {
		t.Fatal(out, spent, service.calls)
	}
	refusing = fence.ErrReused
	if out := ask("one", body); out.Status != "unknown" || out.Code != "repeated" {
		t.Fatal(out)
	}
	refusing = fence.ErrInvalid
	if out := ask("two", body); out.Status != "refused" {
		t.Fatal(out)
	}
	if service.calls != 1 {
		t.Fatal(service.calls)
	}
}

func TestReplayOnlyReturnsTheFirstAnswerToTheSameRequest(t *testing.T) {
	service := &ledger{}
	call := acknowledge
	call.Replay = func(*wire.ChatOperationKey) bool { return true }
	method := call.Once(fence.New().Claim, "repeated", passed)(opened(t, service))
	req := envelope.Request{
		OperationID: "one",
		Body:        []byte(body),
	}
	for range 2 {
		out, err := method.Handle(t.Context(), req)
		if err != nil || out.Status != "ok" || service.calls != 1 {
			t.Fatal(out, err, service.calls)
		}
		out.Status = "annotated"
	}
	req.Body = []byte(`{"operationId":"0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e91"}`)
	if out, err := method.Handle(t.Context(), req); err != nil || out.Status != "unknown" || service.calls != 1 {
		t.Fatal(out, err, service.calls)
	}
}
