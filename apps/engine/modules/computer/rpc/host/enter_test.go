package host

import "testing"

func TestEnterAnswersTheAdmission(t *testing.T) {
	s := serve(t)
	s.ok("computer.desktop.enter", `{"kind":"codex-host-task","operationId":"one"}`, `{"admission":"closed"}`)
	s.ok("computer.desktop.facts", `{"counter":"1",`+quiet+`}`, `{"applied":true}`)
	s.ok("computer.desktop.enter", `{"kind":"codex-host-task","operationId":"one"}`, `{"admission":"entered"}`)
	if got := s.call("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"one"}`); got.Status != "refused" || got.Code != "invalid_ingress_request" || got.Data != nil {
		t.Fatal(got.Status, got.Code)
	}
}
