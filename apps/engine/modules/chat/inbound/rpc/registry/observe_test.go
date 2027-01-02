package registry

import (
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestObserveRoundTripsEveryFact(t *testing.T) {
	h := opened(t)
	h.admit()
	observe := func(fact string) *wire.TaskRegistryTask {
		t.Helper()
		return h.change("task.registry.observe", h.of(`{"taskId":"t",`+fact+`}`)).Task
	}
	if got := observe(`"window":"failed"`).Lifecycle; got != "failed" {
		t.Fatal(got)
	}
	if got := observe(`"window":"opened"`).Lifecycle; got != "idle" {
		t.Fatal(got)
	}
	if got := observe(`"activity":"running"`).Lifecycle; got != "running" {
		t.Fatal(got)
	}
	if got := observe(`"activity":"idle"`).Lifecycle; got != "completed" {
		t.Fatal(got)
	}
	if got := observe(`"conversation":{"url":"https://chatgpt.com/c/1"}`).ConversationUrl; got == nil || *got != "https://chatgpt.com/c/1" {
		t.Fatal(got)
	}
	if got := observe(`"conversation":{}`).ConversationUrl; got != nil {
		t.Fatal(*got)
	}
	source, code := "retained_agent", "CODE"
	want := &wire.TaskRegistryContext{
		Epoch:  "9007199254740991",
		Phase:  "blocked",
		Source: &source,
		Code:   &code,
	}
	if got := observe(`"context":{"summary":{"epoch":"9007199254740991","phase":"blocked","source":"retained_agent","code":"CODE"}}`).Context; !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	if got := observe(`"context":{}`).Context; got != nil {
		t.Fatalf("%+v", got)
	}
	// The last is the fact about a working Agent, which no desktop reports.
	for _, body := range []string{`{"taskId":"t"}`, `{"taskId":"t","window":"opened","activity":"idle"}`, `{"taskId":"t","agent":{}}`} {
		h.refused("task.registry.observe", h.of(body), "invalid_ingress_request")
	}
	// The sender's parser decides; this backend still refuses what its own rule
	// cannot take.
	h.refused("task.registry.observe", h.of(`{"taskId":"t","conversation":{"url":"chatgpt.com"}}`), "TASK_COMMAND_INVALID")
}
