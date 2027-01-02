package lifecycle

import (
	"encoding/json"
	"fmt"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// Codec implements repo.LifecycleCodec.
type Codec struct{}

// EncodeFrame writes each frame as an object with sorted keys. The message item is
// always output 0, with its one content part 0.
func (Codec) EncodeFrame(e stream.ResponseEvent) ([]byte, error) {
	frame := map[string]any{
		"type":            e.Type,
		"sequence_number": e.Sequence,
	}
	switch e.Type {
	case "response.created", "response.completed", "response.failed":
		if e.Response == nil {
			return nil, fmt.Errorf("response event %q without a response", e.Type)
		}
		frame["response"] = responseRecord(*e.Response, e.Type == "response.failed")
	case "response.output_item.added", "response.output_item.done":
		if e.Message == nil {
			return nil, fmt.Errorf("response event %q without an item", e.Type)
		}
		frame["output_index"], frame["item"] = 0, messageItem(*e.Message)
	case "response.content_part.added", "response.content_part.done":
		frame["item_id"], frame["output_index"], frame["content_index"], frame["part"] = e.ItemID, 0, 0, textPart(e.Text)
	case "response.output_text.delta":
		frame["item_id"], frame["output_index"], frame["content_index"], frame["delta"] = e.ItemID, 0, 0, e.Text
	case "response.output_text.done":
		frame["item_id"], frame["output_index"], frame["content_index"], frame["text"] = e.ItemID, 0, 0, e.Text
	default:
		return nil, fmt.Errorf("unknown response event %q", e.Type)
	}
	return json.Marshal(frame)
}

func responseRecord(r stream.ResponseSnapshot, failed bool) map[string]any {
	items := []any{}
	if r.Message != nil {
		items = append(items, messageItem(*r.Message))
	}
	record := map[string]any{
		"id":     r.ID,
		"object": "response",
		"model":  r.Model,
		"status": r.Status,
		"output": items,
	}
	if failed {
		record["error"] = map[string]any{
			"code":    r.ErrorCode,
			"message": r.ErrorCode,
		}
	}
	return record
}

func textPart(text string) map[string]any {
	return map[string]any{
		"type":        "output_text",
		"text":        text,
		"annotations": []any{},
	}
}

func messageItem(m stream.ResponseMessage) map[string]any {
	content := []any{}
	if m.Text != "" {
		content = append(content, textPart(m.Text))
	}
	return map[string]any{
		"id":      m.ID,
		"type":    "message",
		"role":    "assistant",
		"status":  m.Status,
		"content": content,
	}
}

var _ repoport.LifecycleCodec = Codec{}
