package planresponses

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/app/services/inference"
)

func event(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return "data: " + string(raw) + "\n\n"
}

func created(id string) string {
	return event(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress"}})
}

func delta(text string) string {
	return event(map[string]any{"type": "response.output_text.delta", "delta": text})
}

func terminal(id, status string) string {
	return event(map[string]any{"type": "response." + status, "response": map[string]any{"id": id, "status": status}})
}

type fragmentReader struct {
	source io.Reader
	size   int
}

func (f fragmentReader) Read(p []byte) (int, error) {
	if len(p) > f.size {
		p = p[:f.size]
	}
	return f.source.Read(p)
}

func TestArbitrarilyFragmentedUTF8AndSSEFraming(t *testing.T) {
	for _, size := range []int{1, 2, 3, 7, 4096} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			wire := ": keepalive\r\n\r\n" + strings.ReplaceAll(created("response_1"), "\n", "\r\n") + "event: response.output_text.delta\r\ndata: {\r\ndata: \"type\":\"response.output_text.delta\",\"delta\":\"Привет 👾\"}\r\n\r\n" + terminal("response_1", "completed") + "data: [DONE]\n\n"
			got := consume(context.Background(), fragmentReader{source: strings.NewReader(wire), size: size})
			if got.State != inference.Completed || got.Text != "Привет 👾" || got.ResponseID != "response_1" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestEmptyCompletedTextIsAValidReceipt(t *testing.T) {
	got := consume(context.Background(), strings.NewReader(created("r")+terminal("r", "completed")))
	if got.State != inference.Completed || got.Text != "" || got.Code != "" {
		t.Fatalf("%+v", got)
	}
}

func TestStreamFailureRegressionsNeverPublishPartial(t *testing.T) {
	partial := created("response_1") + delta("PRIVATE_PARTIAL")
	cases := map[string]string{
		"empty": "", "missing_terminal": partial,
		"delta_before_created":     delta("PRIVATE_PARTIAL"),
		"wrong_response_id":        partial + terminal("response_2", "completed"),
		"wrong_delta_id":           created("response_1") + event(map[string]any{"type": "response.output_text.delta", "response_id": "other", "delta": "PRIVATE_PARTIAL"}),
		"null_delta_id":            created("response_1") + `data: {"type":"response.output_text.delta","response_id":null,"delta":"PRIVATE_PARTIAL"}` + "\n\n",
		"wrong_status":             partial + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "response_1", "status": "failed"}}),
		"duplicate_created":        partial + created("response_1"),
		"duplicate_terminal":       partial + terminal("response_1", "completed") + terminal("response_1", "completed"),
		"data_after_terminal":      partial + terminal("response_1", "completed") + delta("late"),
		"done_without_receipt":     partial + "data: [DONE]\n\n",
		"duplicate_done_marker":    partial + terminal("response_1", "completed") + "data: [DONE]\n\ndata: [DONE]\n\n",
		"error_after_partial":      partial + event(map[string]any{"type": "error", "error": map[string]any{"code": "PRIVATE_ERROR", "message": "PRIVATE_MESSAGE"}}),
		"invalid_json":             partial + "data: {\n\n",
		"duplicate_json":           partial + `data: {"type":"response.completed","type":"response.failed","response":{"id":"response_1","status":"failed"}}` + "\n\n",
		"nested_duplicate_json":    partial + `data: {"type":"response.completed","response":{"id":"response_1","id":"response_2","status":"completed"}}` + "\n\n",
		"trailing_json":            partial + `data: {"type":"response.completed","response":{"id":"response_1","status":"completed"}} {}` + "\n\n",
		"invalid_utf8":             partial + "data: {\"type\":\"\xff\"}\n\n",
		"unpaired_surrogate":       partial + `data: {"type":"response.output_text.delta","delta":"\ud800"}` + "\n\n",
		"event_type_mismatch":      partial + "event: response.failed\n" + terminal("response_1", "completed"),
		"unterminated_terminal":    partial + strings.TrimSuffix(terminal("response_1", "completed"), "\n"),
		"unknown_event":            partial + event(map[string]any{"type": "response.tools.success"}),
		"text_done_mismatch":       partial + event(map[string]any{"type": "response.output_text.done", "text": "other"}),
		"delta_after_text_done":    partial + event(map[string]any{"type": "response.output_text.done", "text": "PRIVATE_PARTIAL"}) + delta("late"),
		"sequence_gap":             `data: {"type":"response.created","sequence_number":0,"response":{"id":"response_1","status":"in_progress"}}` + "\n\n" + `data: {"type":"response.completed","sequence_number":2,"response":{"id":"response_1","status":"completed"}}` + "\n\n",
		"sequence_dropped":         `data: {"type":"response.created","sequence_number":0,"response":{"id":"response_1","status":"in_progress"}}` + "\n\n" + terminal("response_1", "completed"),
		"sequence_nonzero_start":   `data: {"type":"response.created","sequence_number":1,"response":{"id":"response_1","status":"in_progress"}}` + "\n\n",
		"terminal_function_call":   partial + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "response_1", "status": "completed", "output": []any{map[string]any{"id": "tool_1", "type": "function_call", "name": "shell", "arguments": `{}`}}}}),
		"terminal_output_mismatch": partial + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "response_1", "status": "completed", "output": []any{map[string]any{"id": "message_1", "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "other"}}}}}}),
	}
	for name, wire := range cases {
		t.Run(name, func(t *testing.T) {
			got := consume(context.Background(), strings.NewReader(wire))
			if got.State != inference.Unknown || got.Text != "" || got.Code == "" {
				t.Fatalf("bad stream accepted: %+v", got)
			}
			encoded, _ := json.Marshal(got)
			if strings.Contains(string(encoded), "PRIVATE") {
				t.Fatal("partial text or raw diagnostics escaped")
			}
		})
	}
}

func TestTerminalFailureAndIncompleteAreKnownWithoutPartialText(t *testing.T) {
	for _, status := range []string{"failed", "incomplete"} {
		t.Run(status, func(t *testing.T) {
			got := consume(context.Background(), strings.NewReader(created("r")+delta("PRIVATE_PARTIAL")+terminal("r", status)))
			if got.State != inference.Failed || got.ResponseID != "r" || got.Text != "" || got.Code == "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestEveryStreamCapacityIsBounded(t *testing.T) {
	cases := map[string]string{
		"frame":           created("r") + "data: " + strings.Repeat("x", MaxFrameBytes+1) + "\n\n",
		"multiline_frame": created("r") + strings.Repeat("data: "+strings.Repeat("x", 1024)+"\n", MaxFrameBytes/1024+1) + "\n",
		"events":          created("r") + strings.Repeat(event(map[string]any{"type": "response.in_progress", "response": map[string]any{"id": "r", "status": "in_progress"}}), MaxEvents),
		"text":            created("r") + delta(strings.Repeat("x", inference.MaxOutputBytes+1)),
		"bytes":           strings.Repeat(":"+strings.Repeat("x", 1022)+"\n", MaxStreamBytes/1024+1),
	}
	for name, wire := range cases {
		t.Run(name, func(t *testing.T) {
			got := consume(context.Background(), strings.NewReader(wire))
			if got.State != inference.Unknown || got.Code != StreamLimit || got.Text != "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestCompletedFinalItemsRequireCompletedStatusWhenSupplied(t *testing.T) {
	for _, status := range []string{"incomplete", "in_progress", "", "completed", "omitted", "null"} {
		t.Run(status, func(t *testing.T) {
			item := messageItem("m", "summary")
			if status == "omitted" {
				delete(item, "status")
			} else if status == "null" {
				item["status"] = nil
			} else {
				item["status"] = status
			}
			wire := created("r") + delta("summary") + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "completed", "output": []any{item}}})
			got := consume(context.Background(), strings.NewReader(wire))
			if status == "completed" || status == "omitted" {
				if got.State != inference.Completed || got.Text != "summary" {
					t.Fatalf("valid status refused: %+v", got)
				}
			} else if got.State != inference.Unknown || got.Text != "" {
				t.Fatalf("nonterminal final item accepted: %+v", got)
			}
		})
	}
}

func itemEvent(kind, id string, index int, item map[string]any) string {
	return event(map[string]any{"type": kind, "response_id": "r", "output_index": index, "item_id": id, "item": item})
}

func textEvent(kind, id string, output, content int, field, value string) string {
	return event(map[string]any{"type": kind, "response_id": "r", "output_index": output, "content_index": content, "item_id": id, field: value})
}

func messageItem(id, text string) map[string]any {
	return map[string]any{"id": id, "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": text}}}
}

func TestOutputItemCorrelationAndFinalText(t *testing.T) {
	added := map[string]any{"id": "message_1", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}
	wire := created("r") + itemEvent("response.output_item.added", "message_1", 0, added)
	wire += event(map[string]any{"type": "response.content_part.added", "response_id": "r", "item_id": "message_1", "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": ""}})
	wire += textEvent("response.output_text.delta", "message_1", 0, 0, "delta", "selected summary")
	wire += textEvent("response.output_text.done", "message_1", 0, 0, "text", "selected summary")
	wire += event(map[string]any{"type": "response.content_part.done", "response_id": "r", "item_id": "message_1", "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "selected summary"}})
	wire += itemEvent("response.output_item.done", "message_1", 0, messageItem("message_1", "selected summary"))
	wire += event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "completed", "output": []any{messageItem("message_1", "selected summary")}}})
	got := consume(context.Background(), strings.NewReader(wire))
	if got.State != inference.Completed || got.Text != "selected summary" {
		t.Fatalf("%+v", got)
	}
	for name, broken := range map[string]string{
		"foreign_item":                    created("r") + itemEvent("response.output_item.added", "message_1", 0, added) + textEvent("response.output_text.delta", "other", 0, 0, "delta", "secret"),
		"unknown_item":                    created("r") + textEvent("response.output_text.delta", "message_1", 0, 0, "delta", "secret"),
		"foreign_index":                   created("r") + itemEvent("response.output_item.added", "message_1", 0, added) + textEvent("response.output_text.delta", "message_1", 1, 0, "delta", "secret"),
		"missing_item_field":              created("r") + event(map[string]any{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "delta": "secret"}),
		"duplicate_item":                  created("r") + itemEvent("response.output_item.added", "message_1", 0, added) + itemEvent("response.output_item.added", "message_1", 1, added),
		"tool_added":                      created("r") + itemEvent("response.output_item.added", "tool_1", 0, map[string]any{"id": "tool_1", "type": "function_call"}),
		"done_wrong_text":                 created("r") + itemEvent("response.output_item.added", "message_1", 0, added) + textEvent("response.output_text.delta", "message_1", 0, 0, "delta", "secret") + itemEvent("response.output_item.done", "message_1", 0, messageItem("message_1", "wrong")),
		"missing_final_output_after_item": created("r") + itemEvent("response.output_item.added", "message_1", 0, added) + terminal("r", "completed"),
		"reasoning_as_visible_text":       created("r") + delta("secret") + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "completed", "output": []any{map[string]any{"id": "reasoning_1", "type": "reasoning", "content": []any{map[string]any{"type": "output_text", "text": "secret"}}}}}}),
	} {
		t.Run(name, func(t *testing.T) {
			got := consume(context.Background(), strings.NewReader(broken))
			if got.State != inference.Unknown || got.Text != "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestCorrelatedSequencesAndRefusal(t *testing.T) {
	wire := `data: {"type":"response.created","sequence_number":0,"response":{"id":"r","status":"in_progress"}}` + "\n\n" + `data: {"type":"response.completed","sequence_number":1,"response":{"id":"r","status":"completed","output":[]}}` + "\n\n"
	if got := consume(context.Background(), strings.NewReader(wire)); got.State != inference.Completed {
		t.Fatalf("%+v", got)
	}
	wire = created("r") + event(map[string]any{"type": "response.refusal.delta", "delta": "PRIVATE_REASON"}) + terminal("r", "completed")
	if got := consume(context.Background(), strings.NewReader(wire)); got.State != inference.Failed || got.Code != ProviderRefused || got.Text != "" {
		t.Fatalf("%+v", got)
	}
}

type faultReader struct{ prefix *strings.Reader }

func (r faultReader) Read(p []byte) (int, error) {
	if r.prefix.Len() != 0 {
		return r.prefix.Read(p)
	}
	return 0, fmt.Errorf("PRIVATE_IO_DIAGNOSTIC")
}

func TestStreamReadFailureIsUnknown(t *testing.T) {
	got := consume(context.Background(), faultReader{prefix: strings.NewReader(created("r") + delta("PRIVATE_PARTIAL"))})
	if got.State != inference.Unknown || got.Code != TransportUnknown || got.Text != "" {
		t.Fatalf("%+v", got)
	}
}

// These properties exercise bounded synthetic streams, not provider effects.
// A short fuzz run is useful mutation evidence, not exhaustive protocol proof.
func FuzzStreamFragmentationAndFailClosedMutations(f *testing.F) {
	for _, seed := range []struct {
		raw        string
		size, mode uint8
	}{
		{"", 0, 0},
		{created("r") + delta("é猫🐈") + terminal("r", "completed"), 0, 0},
		{": keepalive\r\n\r\n" + created("r") + terminal("r", "completed"), 7, 0},
		{"data: {\"type\":\"\xff\"}\n\n", 1, 0},
		{created("r") + delta("partial"), 3, 0},
	} {
		f.Add([]byte(seed.raw), seed.size, seed.mode)
	}
	for mode := uint8(1); mode < 24; mode++ {
		f.Add([]byte("é猫🐈\nselected text"), mode, mode)
	}
	f.Fuzz(func(t *testing.T, data []byte, fragment, mode uint8) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		wire, wantCompletion := mutationWire(data, mode%24)
		baseline := consume(context.Background(), bytes.NewReader(wire))
		fragmented := consume(context.Background(), fragmentReader{source: bytes.NewReader(wire), size: 1 + int(fragment%32)})
		if baseline != fragmented {
			t.Fatalf("fragmentation changed the classified outcome: baseline=%+v fragmented=%+v", baseline, fragmented)
		}
		if baseline.State != inference.Completed && baseline.Text != "" {
			t.Fatalf("non-completed stream disclosed text: %+v", baseline)
		}
		if baseline.State == inference.Completed && (baseline.Code != "" || !identifier(baseline.ResponseID) || !utf8.ValidString(baseline.Text) || len(baseline.Text) > inference.MaxOutputBytes) {
			t.Fatalf("unbounded or malformed completion: %+v", baseline)
		}
		if mode%24 == 0 {
			return
		} // Arbitrary bytes may represent a valid receipt.
		if wantCompletion {
			if baseline.State != inference.Completed || baseline.Text != strings.ToValidUTF8(string(data), "\ufffd") {
				t.Fatalf("valid generated stream refused: %+v", baseline)
			}
		} else if baseline.State == inference.Completed || baseline.Text != "" || baseline.Code == "" {
			t.Fatalf("mutated stream did not fail closed: %+v", baseline)
		}
	})
}

func mutationWire(data []byte, mode uint8) ([]byte, bool) {
	if mode == 0 {
		return data, false
	}
	text := strings.ToValidUTF8(string(data), "\ufffd")
	prefix := created("r") + delta(text)
	valid := prefix + terminal("r", "completed")
	var wire string
	switch mode {
	case 1:
		return []byte(valid), true
	case 2:
		wire = prefix // EOF without a terminal receipt.
	case 3:
		wire = prefix + terminal("foreign", "completed")
	case 4:
		wire = prefix + event(map[string]any{"type": "error", "message": "PRIVATE_DIAGNOSTIC"})
	case 5:
		wire = prefix + "data: {\n\n"
	case 6:
		wire = prefix + `data: {"type":"error","type":"response.completed","response":{"id":"r","status":"completed"}}` + "\n\n"
	case 7:
		wire = prefix + `data: {"type":"error","Type":"response.completed","response":{"id":"r","status":"completed"}}` + "\n\n"
	case 8:
		wire = prefix + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "failed"}})
	case 9:
		wire = prefix + created("r") + terminal("r", "completed")
	case 10:
		wire = delta(text) + created("r") + terminal("r", "completed")
	case 11:
		wire = valid + terminal("r", "completed")
	case 12:
		wire = valid + delta("late")
	case 13:
		wire = prefix + "data: {\"type\":\"response.output_text.delta\",\"delta\":\"\xff\"}\n\n" + terminal("r", "completed")
	case 14:
		wire = strings.TrimSuffix(valid, "\n")
	case 15:
		wire = prefix + "data: [DONE]\n\n"
	case 16:
		wire = `data: {"type":"response.created","sequence_number":0,"response":{"id":"r","status":"in_progress"}}` + "\n\n" + `data: {"type":"response.completed","sequence_number":2,"response":{"id":"r","status":"completed"}}` + "\n\n"
	case 17:
		wire = prefix + event(map[string]any{"type": "response.output_text.delta", "item_id": "foreign", "output_index": 0, "content_index": 0, "delta": "late"})
	case 18:
		wire = prefix + `data: {"type":"response.completed","response":{"id":"r","ſtatus":"completed"}}` + "\n\n"
	case 19:
		item := messageItem("m", text)
		item["status"] = "incomplete"
		wire = prefix + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "completed", "output": []any{item}}})
	case 20:
		wire = prefix + event(map[string]any{"type": "response.output_text.done", "text": text + "foreign"})
	case 21:
		wire = prefix + terminal("r", "failed") // Known remote failure still suppresses partial text.
	case 22:
		wire = prefix + terminal("r", "incomplete")
	case 23:
		wire = prefix + event(map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "status": "completed", "output": []any{map[string]any{"id": "tool", "type": "function_call", "call_id": "call_1", "name": "shell", "arguments": `{}`}}}})
	}
	return []byte(wire), false
}

func TestEveryTruncationBeforeTerminalReceiptFailsClosed(t *testing.T) {
	wire := []byte(created("r") + delta("é猫🐈") + terminal("r", "completed"))
	for cut := 0; cut < len(wire); cut++ {
		got := consume(context.Background(), fragmentReader{source: bytes.NewReader(wire[:cut]), size: 1})
		if got.State == inference.Completed || got.Text != "" || got.Code == "" {
			t.Fatalf("truncation %d accepted: %+v", cut, got)
		}
	}
}

func TestRequestItemAndEncodedByteCapBoundaries(t *testing.T) {
	r := fixtureRequest()
	r.Input = make([]inference.InputItem, inference.MaxInputItems)
	for i := range r.Input {
		r.Input[i] = inference.InputItem{Kind: "message", Role: "user"}
	}
	if _, ok := requestBody(r); !ok {
		t.Fatal("maximum admitted item count refused")
	}
	r.Input = append(r.Input, inference.InputItem{Kind: "message", Role: "user"})
	if _, ok := requestBody(r); ok {
		t.Fatal("item cap exceeded")
	}
	// ASCII content makes each additional input byte increase both encoded
	// representations by one. Find the actual effective boundary, rather than
	// treating raw content length as the complete request size.
	r = fixtureRequest()
	low, high := 0, inference.MaxInputBytes+1
	for low+1 < high {
		middle := low + (high-low)/2
		r.Input[0].Content = strings.Repeat("x", middle)
		if _, ok := requestBody(r); ok {
			low = middle
		} else {
			high = middle
		}
	}
	r.Input[0].Content = strings.Repeat("x", low)
	body, ok := requestBody(r)
	canonical, err := json.Marshal(r.Input)
	if !ok || err != nil || len(body) != inference.MaxInputBytes && len(canonical) != inference.MaxInputBytes {
		t.Fatalf("effective encoded boundary missing: body=%d canonical=%d accepted=%v", len(body), len(canonical), ok)
	}
	r.Input[0].Content += "x"
	if _, ok := requestBody(r); ok {
		t.Fatal("one byte above effective cap admitted")
	}
}

func TestStreamExactCapacityBoundaries(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		text := strings.Repeat("x", inference.MaxOutputBytes)
		got := consume(context.Background(), strings.NewReader(created("r")+delta(text)+terminal("r", "completed")))
		if got.State != inference.Completed || got.Text != text {
			t.Fatalf("exact text cap refused: %+v", got)
		}
	})
	t.Run("events", func(t *testing.T) {
		progress := event(map[string]any{"type": "response.in_progress", "response": map[string]any{"id": "r", "status": "in_progress"}})
		wire := created("r") + strings.Repeat(progress, MaxEvents-2) + terminal("r", "completed")
		got := consume(context.Background(), strings.NewReader(wire))
		if got.State != inference.Completed {
			t.Fatalf("exact event cap refused: %+v", got)
		}
	})
	t.Run("line", func(t *testing.T) {
		base := `data: {"type":"response.output_text.delta","delta":"","opaque_metadata":"` + `"}` + "\n"
		line := `data: {"type":"response.output_text.delta","delta":"","opaque_metadata":"` + strings.Repeat("x", MaxFrameBytes-len(base)) + `"}` + "\n"
		if len(line) != MaxFrameBytes {
			t.Fatal("fixture does not reach exact line cap")
		}
		got := consume(context.Background(), strings.NewReader(created("r")+line+"\n"+terminal("r", "completed")))
		if got.State != inference.Completed {
			t.Fatalf("exact line cap refused: %+v", got)
		}
		tooLarge := strings.Replace(line, `opaque_metadata":"`, `opaque_metadata":"x`, 1)
		got = consume(context.Background(), strings.NewReader(created("r")+tooLarge+"\n"+terminal("r", "completed")))
		if got.State != inference.Unknown || got.Code != StreamLimit || got.Text != "" {
			t.Fatalf("line above cap admitted: %+v", got)
		}
	})
}
