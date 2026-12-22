package route

import (
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAdmissionStepsAnswerTheirIDs(t *testing.T) {
	h := newHarness(t)
	got := decode[wire.ChatRouteReceived](h, "receive", receive("t", "a"))
	if got.Turn == "0" || got.Round == "0" || got.Continuation {
		t.Fatal(got)
	}
	admit := fmt.Sprintf(`{"turn":%q,"intent":%q}`, got.Turn, digest("intent"))
	h.expect("begin", only(got.Turn), "refused FAROL_TURN_STATE_INVALID")
	h.expect("admit", admit, `{}`)
	h.expect("admit", admit, "refused FAROL_TURN_STATE_INVALID")
	h.expect("abandon", only(got.Turn), "refused FAROL_TURN_STATE_INVALID")
	// A repeat of an open turn that replays none of its calls.
	h.expect("receive", receive("t", "a"), "refused FAROL_CONTINUATION_REQUIRED")
	begun := decode[wire.ChatRouteBegun](h, "begin", only(got.Turn))
	if begun.Epoch != "1" || begun.Admission != "admission-t" {
		t.Fatal(begun)
	}
	h.expect("start", only(got.Turn), `{"epoch":"1"}`)
	h.expect("start", only(got.Turn), "refused FAROL_TURN_STATE_INVALID")
	h.ran("begin t,launch t")

	refused := h.admitted("u", "a")
	h.call("begin", only(refused.Turn))
	h.expect("refuse", fmt.Sprintf(`{"turn":%q,"code":"ROUTE_B_REFUSED"}`, refused.Turn), `{"host":"failed","code":"ROUTE_B_REFUSED"}`)

	dropped := decode[wire.ChatRouteReceived](h, "receive", receive("v", "a"))
	h.expect("abandon", only(dropped.Turn), `{}`)
}

// A mention of an issued call that no turn has is a continuation of nothing.
func TestReceiveReadsTheMentions(t *testing.T) {
	h := newHarness(t)
	tagged := "farol_call_" + digest("ta")[:16] + "0000000000000000"
	body := fmt.Sprintf(`{"thread":"t","key":%q,"binding":%q,"mentions":[{"id":%q,"call":true}]}`, digest("ta"), digest("binding"), tagged)
	h.expect("receive", body, "refused FAROL_CONTINUATION_NOT_FOUND")
	h.expect("receive", `{"thread":"t","key":"`+digest("ta")+`","binding":"`+digest("binding")+`","mentions":[{"id":"call_1","call":true}]}`,
		"refused invalid_ingress_request")
}
