package inference_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/inference"
)

func TestInputExactByteAndItemBoundaries(t *testing.T) {
	model := inference.ModelSelection{Slug: "controlled-model", Effort: "high", CapabilityEvidence: "controlled-capability", CatalogueEpoch: 1}
	request := inference.Dispatch{Model: model, Input: []inference.InputItem{{Kind: "message", Role: "user"}}}
	empty, err := json.Marshal(request.Input)
	if err != nil {
		t.Fatal(err)
	}
	request.Input[0].Content = strings.Repeat("x", inference.MaxInputBytes-len(empty))
	encoded, _ := json.Marshal(request.Input)
	if len(encoded) != inference.MaxInputBytes || inference.ValidateRequest(request) != nil {
		t.Fatal("exact input byte limit refused")
	}
	request.Input[0].Content += "x"
	if inference.ValidateRequest(request) == nil {
		t.Fatal("input byte overflow admitted")
	}
	request.Input = make([]inference.InputItem, inference.MaxInputItems)
	for i := range request.Input {
		request.Input[i] = inference.InputItem{Kind: "message", Role: "user", Content: "🌊"}
	}
	if inference.ValidateRequest(request) != nil {
		t.Fatal("exact item limit refused")
	}
	request.Input = append(request.Input, request.Input[0])
	if inference.ValidateRequest(request) == nil {
		t.Fatal("item overflow admitted")
	}
}
