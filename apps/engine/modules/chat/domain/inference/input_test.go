package inference_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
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

type shaDigest struct{ input []byte }

func (d *shaDigest) Digest(raw []byte) (string, error) {
	d.input = append([]byte(nil), raw...)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// The input hash of a plan covers exactly these bytes.
func TestInputHashGoldenBytes(t *testing.T) {
	const want = `[{"Kind":"message","Role":"developer","Content":"a\u003cb\u003e\u0026c\u2028ж","CallID":"","Name":"","Arguments":""},{"Kind":"function_call","Role":"","Content":"","CallID":"call","Name":"read","Arguments":"{\"path\":\"\u003c\u0026\u003e\"}"},{"Kind":"function_call_output","Role":"","Content":"","CallID":"call","Name":"","Arguments":""}]`
	d := &shaDigest{}
	items := []inference.InputItem{
		{Kind: "message", Role: "developer", Content: "a<b>&c\u2028ж"},
		{Kind: "function_call", CallID: "call", Name: "read", Arguments: `{"path":"<&>"}`},
		{Kind: "function_call_output", CallID: "call"},
	}
	hash, err := inference.InputHash(d, items)
	sum := sha256.Sum256([]byte(want))
	if err != nil || string(d.input) != want || hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("changed bytes: InputHash %s %v", d.input, err)
	}
}
