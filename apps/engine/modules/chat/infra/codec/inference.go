package codec

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

// Inference implements client.InferenceIntents.
type Inference struct{}

// inferenceRecord has no tags: the ledger already holds digests of these names.
type inferenceRecord struct {
	Binding inference.Binding
	Request inference.Dispatch
}

func (Inference) Intent(binding inference.Binding, request inference.Dispatch) ([]byte, error) {
	return json.Marshal(inferenceRecord{binding, request})
}

var _ client.InferenceIntents = Inference{}
