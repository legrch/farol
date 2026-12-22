package route

import (
	"fmt"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func (h *harness) called(id, request, value string) string {
	h.t.Helper()
	return decode[wire.ChatRouteCalled](h, "call", fmt.Sprintf(`{"turn":%q,"request":%q,"digest":%q}`, id, request, digest(value))).CallId
}

// output is a continuation that replays one call and its output, or an output
// that is no bounded text when value is empty.
func output(id, thread, name, call, value string) string {
	echoed := fmt.Sprintf(`{"id":%q,"digest":%q}`, call, digest(value))
	if value == "" {
		echoed = fmt.Sprintf(`{"id":%q}`, call)
	}
	return fmt.Sprintf(`{"turn":%q,"key":%q,"binding":%q,"unreadable":false,"calls":[{"id":%q,"digest":%q}],"outputs":[%s]}`,
		id, digest(thread+name), digest("binding"), call, digest("call"), echoed)
}

func TestAToolRoundCrossesAsIDsAndDigests(t *testing.T) {
	h := newHarness(t)
	got, _ := h.sent("t", "a")
	call := h.called(got.Turn, "one", "call")
	if !strings.HasPrefix(call, "farol_call_"+digest("ta")[:16]) {
		t.Fatal(call)
	}
	h.expect("call", fmt.Sprintf(`{"turn":%q,"request":"two","digest":%q}`, got.Turn, digest("call")),
		"refused FAROL_TOOL_CALL_STATE_INVALID")
	h.expect("finish", fmt.Sprintf(`{"turn":%q,"round":%q}`, got.Turn, got.Round), `{}`)
	h.expect("output", output(got.Turn, "t", "a", call, ""),
		`refused FAROL_CONTINUATION_INVALID {"reason":"FAROL_CONTINUATION_OUTPUT_INVALID"}`)
	next := decode[wire.ChatRouteOutput](h, "output", output(got.Turn, "t", "a", call, "result"))
	if next.CallId != call || next.Round == got.Round || next.Host != nil || next.Code != nil {
		t.Fatal(next)
	}
	h.expect("deliver", fmt.Sprintf(`{"turn":%q,"answer":true}`, got.Turn), `{}`)
	h.expect("break", only(got.Turn), `{}`)
	h.expect("deliver", fmt.Sprintf(`{"turn":%q,"answer":true}`, got.Turn), "refused FAROL_PROVIDER_STREAM_INVALID")
}

// A page that ended with a call pending: its output hears how.
func TestAnOutputAfterThePageEndedHearsTheVerdict(t *testing.T) {
	h := newHarness(t)
	got, _ := h.sent("t", "a")
	call := h.called(got.Turn, "one", "call")
	h.expect("finish", fmt.Sprintf(`{"turn":%q,"round":%q}`, got.Turn, got.Round), `{}`)
	h.expect("settle", fmt.Sprintf(`{"turn":%q,"state":"unknown","code":"CHATGPT_LOST","matches":false}`, got.Turn),
		`{"host":"waiting","acknowledge":false}`)
	next := decode[wire.ChatRouteOutput](h, "output", output(got.Turn, "t", "a", call, "result"))
	if next.Host == nil || *next.Host != "failed" || next.Code == nil || *next.Code != "CHATGPT_LOST" {
		t.Fatal(next)
	}
}
