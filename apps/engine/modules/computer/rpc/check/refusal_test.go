package check

import (
	"context"
	"errors"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// pipeCheckFailures are the owner failures the connection-check refusal maps,
// with the outcome each one reaches. The classification order is observable:
// a refusal wins over an unknown outcome and an unrecorded Send over a plain
// unknown. An unclassified failure is passed through.
func pipeCheckFailures(method, op, body string, onlyUnknown bool) []hostPipeCase {
	unknown := func(code string) hostPipeWant { return hostPipeWant{status: "unknown", code: code} }
	cases := []hostPipeCase{
		{name: "owner-unknown", method: method, operationID: op, body: body, err: domain.ErrUnknown, want: unknown(pipeCheckUnknown)},
		{name: "no-owner", method: method, operationID: op, body: body, noOwner: true, want: hostPipeWant{unavailable: true}},
	}
	if onlyUnknown {
		return cases
	}
	return append(cases,
		hostPipeCase{name: "owner-refused", method: method, operationID: op, body: body, err: domain.ErrRefused, want: hostPipeWant{status: "refused", code: pipeCheckRefused}},
		hostPipeCase{name: "owner-busy", method: method, operationID: op, body: body, err: domain.ErrBusy, want: hostPipeWant{status: "refused", code: "CHATGPT_TASK_IN_PROGRESS"}},
		hostPipeCase{name: "owner-send-unrecorded", method: method, operationID: op, body: body, err: errors.Join(domain.ErrUnknown, domain.ErrSendUnrecorded), want: unknown(pipeCheckUnrecorded)},
		hostPipeCase{name: "owner-send-unrecorded-alone", method: method, operationID: op, body: body, err: domain.ErrSendUnrecorded, want: unknown(pipeCheckUnrecorded)},
		hostPipeCase{name: "refused-wins-over-unknown", method: method, operationID: op, body: body, err: errors.Join(domain.ErrRefused, domain.ErrUnknown), want: hostPipeWant{status: "refused", code: pipeCheckRefused}},
		hostPipeCase{name: "owner-unclassified-passes-through", method: method, operationID: op, body: body, err: errors.New("journal write failed"), want: hostPipeWant{passErr: true}},
	)
}

func TestRefusalMapsTheClosedConnectionCheckClasses(t *testing.T) {
	for _, c := range []struct {
		name         string
		err          error
		status, code string
	}{
		{"busy", domain.ErrBusy, "refused", "CHATGPT_TASK_IN_PROGRESS"},
		{"refused", domain.ErrRefused, "refused", pipeCheckRefused},
		{"unreadable", domain.CheckUnreadable, "refused", "CONNECTION_CHECK_HOST_NOT_READY"},
		{"unresolved", domain.CheckUnresolved, "refused", "CONNECTION_CHECK_SETUP_UNRESOLVED"},
		{"not-set-up", domain.CheckNotSetUp, "refused", "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP"},
		{"not-running", domain.CheckNotRunning, "refused", "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"},
		{"no-app", domain.CheckAppRequired, "refused", "CONNECTOR_APP_TARGET_REQUIRED"},
		{"owner-changed", domain.CheckOwnerChanged, "refused", "CONNECTION_CHECK_OWNER_CHANGED"},
		{"challenge-used", domain.CheckChallengeUsed, "refused", "CONNECTION_CHECK_ALREADY_ATTEMPTED"},
		{"unknown", domain.ErrUnknown, "unknown", pipeCheckUnknown},
		{"send-unrecorded", domain.ErrSendUnrecorded, "unknown", pipeCheckUnrecorded},
		{"unknown-with-unrecorded-send", errors.Join(domain.ErrUnknown, domain.ErrSendUnrecorded), "unknown", pipeCheckUnrecorded},
		{"refused-wins-over-unknown", errors.Join(domain.ErrUnknown, domain.ErrRefused), "refused", pipeCheckRefused},
		{"unrecorded-wins-over-unknown", errors.Join(domain.ErrSendUnrecorded, domain.ErrUnknown), "unknown", pipeCheckUnrecorded},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := refusal(c.err)
			if err != nil || out == nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
				t.Fatalf("wrong outcome: %#v %v", out, err)
			}
		})
	}
	failure := errors.New("journal write failed")
	if out, err := refusal(failure); out != nil || err != failure {
		t.Fatalf("an unclassified failure was not passed through: %#v %v", out, err)
	}
	out, err := refusal(errRequest)
	if err != nil || out == nil || out.Status != "refused" || out.Code != pipeInvalid {
		t.Fatalf("a request a method refuses: %#v %v", out, err)
	}
}

func TestAnEndedCallDidNothing(t *testing.T) {
	if !errors.Is(ended(&struct{}{}), context.Canceled) {
		t.Fatal("not a cancelled call")
	}
}
