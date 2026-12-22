package checkpoint

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

const MaxCheckpointBytes = 8 * 1024 * 1024

// A typed port response remains untrusted and must be bounded BEFORE copying or
// encoding it. This also protects callers that did not use DecodeCheckpoint.
func boundedWindow(w budget.Window) bool {
	if !w.Source.Valid() || len(w.Events) > budget.MaxEvents || len(w.Unresolved) > budget.MaxEvents || w.Usage.Bytes < 0 || w.Usage.Bytes > MaxCheckpointBytes || w.Usage.CodePoints < 0 || w.Usage.CodePoints > MaxCheckpointBytes || w.Usage.EstimatedTokens < 0 || w.Usage.EstimatedTokens > MaxCheckpointBytes {
		return false
	}
	total := 0
	turnBytes := func(t budget.Turn) int {
		return len(t.SessionID) + len(t.TaskID) + len(t.ParticipantID) + len(t.TurnID) + len(t.OperationID)
	}
	for _, e := range w.Events {
		if !opaque.Valid(e.ID) || len(e.Text) > budget.MaxEventBytes || len(e.Kind) > 120 || len(e.Outcome) > 120 || len(e.CallID) > 120 || len(e.ToolOperationID) > 120 || len(e.Name) > 120 || (e.Kind != budget.Instruction && !e.Turn.Valid()) {
			return false
		}
		if e.Kind == budget.Instruction && e.Turn != (budget.Turn{}) {
			return false
		}
		// Raw string bytes are a lower bound on JSON size. Estimated fixed
		// overhead must not reject a valid checkpoint that admission accepts.
		total += len(e.Text) + len(e.ID) + len(e.CallID) + len(e.ToolOperationID) + len(e.Name) + len(e.Kind) + len(e.Outcome) + turnBytes(e.Turn)
		if total > MaxCheckpointBytes {
			return false
		}
	}
	for _, u := range w.Unresolved {
		if !u.Turn.Valid() || !opaque.Valid(u.CallID) || !opaque.Valid(u.ToolOperationID) || !opaque.Valid(u.CallEventID) || !opaque.Valid(u.ResultEventID) || u.Outcome != budget.Unknown {
			return false
		}
		total += len(u.CallID) + len(u.ToolOperationID) + len(u.CallEventID) + len(u.ResultEventID) + len(u.Outcome) + turnBytes(u.Turn)
		if total > MaxCheckpointBytes {
			return false
		}
	}
	if w.Summary != nil {
		v := w.Summary
		if v.Source != w.Source || len(v.Text) > budget.MaxEventBytes || !opaque.Valid(v.PromptVersion) || v.Trust != budget.Untrusted {
			return false
		}
		total += len(v.Text)
		if total > MaxCheckpointBytes {
			return false
		}
	}
	return true
}

// DecodeCheckpoint is an untrusted storage/import boundary. Closed decoding
// rejects invented permission/instruction fields instead of interpreting them.
// Semantic acceptance still requires Recover against the current original source.
func DecodeCheckpoint(raw []byte) (budget.Checkpoint, error) {
	if len(raw) == 0 || len(raw) > MaxCheckpointBytes || !utf8.Valid(raw) || !json.Valid(raw) {
		return budget.Checkpoint{}, domaincheckpoint.Invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var checkpoint budget.Checkpoint
	if decoder.Decode(&checkpoint) != nil || checkpoint.Version != 1 || !opaque.Valid(checkpoint.ID) || !opaque.Valid(checkpoint.OperationID) || !boundedWindow(checkpoint.Window) {
		return budget.Checkpoint{}, domaincheckpoint.Invalid
	}
	return checkpoint, nil
}
