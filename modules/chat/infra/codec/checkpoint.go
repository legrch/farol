// Package codec writes and reads the bytes Chat stores, sends and hashes for
// its application services.
package codec

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/domain/budget"
)

// Checkpoint implements capability.CheckpointCodec.
type Checkpoint struct{}

type itemRecord struct {
	Type      string       `json:"type"`
	Role      string       `json:"role,omitempty"`
	Content   []textRecord `json:"content,omitempty"`
	CallID    string       `json:"call_id,omitempty"`
	Name      string       `json:"name,omitempty"`
	Arguments string       `json:"arguments,omitempty"`
	Output    *string      `json:"output,omitempty"`
}

type textRecord struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type historyRecord struct {
	Model string       `json:"model"`
	Input []itemRecord `json:"input"`
	Store bool         `json:"store"`
}

type outputRecord struct {
	SourceOutcome   budget.Outcome `json:"source_outcome"`
	ToolOperationID string         `json:"tool_operation_id"`
	ResultEventID   string         `json:"result_event_id"`
	Turn            budget.Turn    `json:"original_turn"`
	OriginalText    string         `json:"original_text"`
}

type messageRecord struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

type callRecord struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type returnRecord struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

// planItemRecord and planReceiptRecord have no tags: their field names and order
// are what the plan's input and identity hashes already bind. The conversions
// from the port values stop compiling when the two differ.
type planItemRecord struct{ Kind, Role, Content, CallID, Name, Arguments string }

type planReceiptRecord struct {
	CheckpointID, OperationID             string
	Source                                budget.SourceRef
	Policy                                budget.Policy
	InputHash, ProviderHash, IdentityHash string
	Usage, InputUsage                     budget.Metrics
	EstimatedTokens, TokenLimit           uint64
}

type reasoningRecord struct {
	Effort string `json:"effort"`
}

type requestRecord struct {
	Model     string           `json:"model"`
	Input     []any            `json:"input"`
	Store     bool             `json:"store"`
	Stream    bool             `json:"stream"`
	Reasoning *reasoningRecord `json:"reasoning,omitempty"`
}

func (Checkpoint) Encode(checkpoint budget.Checkpoint) ([]byte, error) {
	return json.Marshal(checkpoint)
}

func (Checkpoint) Decode(raw []byte) (budget.Checkpoint, error) {
	if !json.Valid(raw) {
		return budget.Checkpoint{}, budget.Invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var checkpoint budget.Checkpoint
	if err := decoder.Decode(&checkpoint); err != nil {
		return budget.Checkpoint{}, err
	}
	return checkpoint, nil
}

func (Checkpoint) WindowSize(w budget.Window) int {
	raw, _ := json.Marshal(w)
	return len(raw)
}

func (Checkpoint) ValidArguments(arguments string) bool { return json.Valid([]byte(arguments)) }

func (Checkpoint) Summary(summary budget.Summary) string {
	raw, _ := json.Marshal(summary)
	return string(raw)
}

func (Checkpoint) Output(e budget.Event) string {
	raw, _ := json.Marshal(outputRecord{e.Outcome, e.ToolOperationID, e.ID, e.Turn, e.Text})
	return string(raw)
}

func (Checkpoint) History(body capability.HistoryBody) ([]byte, error) {
	var items []itemRecord
	if body.Input != nil {
		items = make([]itemRecord, len(body.Input))
	}
	for n, item := range body.Input {
		var content []textRecord
		for _, text := range item.Content {
			content = append(content, textRecord(text))
		}
		items[n] = itemRecord{Type: item.Type, Role: item.Role, Content: content, CallID: item.CallID, Name: item.Name, Arguments: item.Arguments, Output: item.Output}
	}
	return json.Marshal(historyRecord{body.Model, items, body.Store})
}

func (Checkpoint) PlanItems(items []capability.PlanItem) ([]byte, error) {
	var records []planItemRecord
	if items != nil {
		records = make([]planItemRecord, len(items))
	}
	for n, item := range items {
		records[n] = planItemRecord(item)
	}
	return json.Marshal(records)
}

func (Checkpoint) PlanRequest(model, effort string, items []capability.PlanItem) ([]byte, error) {
	input := make([]any, 0, len(items))
	for _, item := range items {
		switch item.Kind {
		case "message":
			input = append(input, messageRecord{item.Kind, item.Role, item.Content})
		case "function_call":
			input = append(input, callRecord{item.Kind, item.CallID, item.Name, item.Arguments})
		case "function_call_output":
			input = append(input, returnRecord{item.Kind, item.CallID, item.Content})
		default:
			return nil, fmt.Errorf("plan item %q: %w", item.Kind, budget.Invalid)
		}
	}
	return json.Marshal(requestRecord{model, input, false, true, &reasoningRecord{effort}})
}

func (Checkpoint) PlanIdentity(receipt capability.PlanReceipt) []byte {
	raw, _ := json.Marshal(planReceiptRecord(receipt))
	return raw
}

var _ capability.CheckpointCodec = Checkpoint{}
