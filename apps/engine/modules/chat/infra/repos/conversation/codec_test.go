//go:build darwin || linux

package conversation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Every file the TypeScript store wrote is written again byte for byte, and what
// it refused to write is refused here.
func TestEncodeGoldenRows(t *testing.T) {
	for _, row := range rows(t).Saves {
		t.Run(row.Name, func(t *testing.T) {
			record, ok := conversation.NewRecord(row.OperationID, row.Address, row.At)
			if row.File == nil {
				if ok {
					t.Fatalf("TypeScript refuses it, built %+v", record)
				}
				return
			}
			r := opened(t)
			if !ok || r.SaveConversation(context.Background(), record) != "written" {
				t.Fatal("not saved", record, ok)
			}
			if got := content(t, r); got != *row.File {
				t.Fatalf("got  %q\nwant %q", got, *row.File)
			}
			if read, ok := decode([]byte(*row.File)); !ok || read != record {
				t.Fatal("not read back", read, ok)
			}
		})
	}
}

// The control characters no golden address carries.
func TestQuote(t *testing.T) {
	if got, want := quote("\b\f\n\r\t\x00\x1f\u2029"), "\"\\b\\f\\n\\r\\t\\u0000\\u001f\u2029\""; got != want {
		t.Fatalf("%q", got)
	}
}

// A null where a text belongs is not the empty text.
func TestDecodeRefusesNull(t *testing.T) {
	const whole = `{"schema":1,"state":"unresolved","operationId":"` + operation + `","conversationUrl":null,"reason":"CHATGPT_CONVERSATION_URL_UNAVAILABLE","updatedAt":"2026-11-24T10:00:00.000Z"}`
	if _, ok := decode([]byte(whole)); !ok {
		t.Fatal("the whole record is refused")
	}
	for _, broken := range []string{
		`{"schema":null,"state":"unresolved","operationId":"` + operation + `","conversationUrl":null,"reason":"CHATGPT_CONVERSATION_URL_UNAVAILABLE","updatedAt":"2026-11-24T10:00:00.000Z"}`,
		`{"schema":1,"state":null,"operationId":"` + operation + `","conversationUrl":null,"reason":"CHATGPT_CONVERSATION_URL_UNAVAILABLE","updatedAt":"2026-11-24T10:00:00.000Z"}`,
		`{"schema":1,"state":"unresolved","operationId":null,"conversationUrl":null,"reason":"CHATGPT_CONVERSATION_URL_UNAVAILABLE","updatedAt":"2026-11-24T10:00:00.000Z"}`,
		`{"schema":1,"state":"unresolved","operationId":"` + operation + `","conversationUrl":null,"reason":"CHATGPT_CONVERSATION_URL_UNAVAILABLE","updatedAt":null}`,
	} {
		if record, ok := decode([]byte(broken)); ok {
			t.Errorf("read %+v from %s", record, broken)
		}
	}
}
