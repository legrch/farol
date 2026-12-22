package route

import (
	"fmt"
	"testing"
)

func TestSettleAnswersTheHostAndTheAcknowledgement(t *testing.T) {
	h := newHarness(t)
	got, _ := h.sent("t", "a")
	h.expect("deliver", fmt.Sprintf(`{"turn":%q,"answer":true}`, got.Turn), `{}`)
	h.expect("settle", fmt.Sprintf(`{"turn":%q,"state":"completed","matches":true}`, got.Turn), `{"host":"completed","acknowledge":true}`)
	h.expect("settle", fmt.Sprintf(`{"turn":%q,"state":"completed","matches":true}`, got.Turn), "refused FAROL_TURN_STATE_INVALID")

	unsent, _ := h.started("u", "a")
	h.expect("settle", fmt.Sprintf(`{"turn":%q,"state":"not_submitted","code":"CHATGPT_BUSY","matches":false}`, unsent.Turn),
		`{"host":"failed","code":"CHATGPT_BUSY","acknowledge":false}`)
}

func TestLostEndsOnlyTheNamedResponse(t *testing.T) {
	h := newHarness(t)
	got, _ := h.sent("t", "a")
	call := h.called(got.Turn, "one", "call")
	h.expect("lost", fmt.Sprintf(`{"turn":%q,"round":"999"}`, got.Turn), `{"ended":false}`)
	h.expect("lost", fmt.Sprintf(`{"turn":%q,"round":%q}`, got.Turn, got.Round),
		fmt.Sprintf(`{"ended":true,"code":"FAROL_HOST_DELIVERY_LOST","callId":%q}`, call))
}
