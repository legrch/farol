package process

import "testing"

func TestCancelRefusesTheIDOfWhatItCancels(t *testing.T) {
	r, body := route(t), cancelBody()
	out, err := r.call(t, t.Context(), "computer.process.cancel", body.OperationId, encoded(t, body))
	if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || r.built != 0 || r.checked != 0 {
		t.Fatal(out, err)
	}
}
