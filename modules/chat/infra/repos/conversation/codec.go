package conversation

import (
	"encoding/json"
	"strings"

	"github.com/legrch/farol/modules/chat/domain/conversation"
)

const (
	name = "chatgpt-conversation.json"
	// maximum bounds a record that is read.
	maximum = 16 * 1024
)

// encode is the whole file: what JSON.stringify(record, null, 2) writes, and a
// final newline. The record must be valid.
func encode(record conversation.Record) []byte {
	address, reason := "null", "null"
	if record.State == conversation.RecordRetained {
		address = quote(record.Address)
	} else {
		reason = quote(conversation.AddressUnavailable)
	}
	return []byte("{\n  \"schema\": 1,\n  \"state\": " + quote(string(record.State)) +
		",\n  \"operationId\": " + quote(record.OperationID) +
		",\n  \"conversationUrl\": " + address +
		",\n  \"reason\": " + reason +
		",\n  \"updatedAt\": " + quote(record.UpdatedAt) + "\n}\n")
}

// quote is JSON.stringify of a string. encoding/json escapes U+2028 and U+2029,
// which JavaScript writes as they are.
func quote(text string) string {
	const digits = "0123456789abcdef"
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 32 {
				out.WriteString(`\u00`)
				out.WriteByte(digits[r>>4])
				out.WriteByte(digits[r&15])
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

// decode reads a file as the TypeScript store does: exactly the six keys, in
// their own case, the last of repeated ones, and the address as it would have
// been written.
func decode(content []byte) (conversation.Record, bool) {
	var fields map[string]json.RawMessage
	var schema float64
	var state, operation, at, address, reason *string
	if json.Unmarshal(content, &fields) != nil || len(fields) != 6 ||
		json.Unmarshal(fields["schema"], &schema) != nil || schema != 1 {
		return conversation.Record{}, false
	}
	// A missing key is an empty message, which does not unmarshal.
	for key, value := range map[string]**string{
		"state": &state, "operationId": &operation, "updatedAt": &at,
		"conversationUrl": &address, "reason": &reason,
	} {
		if json.Unmarshal(fields[key], value) != nil {
			return conversation.Record{}, false
		}
	}
	if state == nil || operation == nil || at == nil {
		return conversation.Record{}, false
	}
	record := conversation.Record{State: conversation.RecordKind(*state), OperationID: *operation, UpdatedAt: *at}
	switch {
	case record.State == conversation.RecordRetained && address != nil && reason == nil:
		kept, ok := conversation.Address(*address)
		if !ok {
			return conversation.Record{}, false
		}
		record.Address = kept
	case record.State == conversation.RecordUnresolved && address == nil && reason != nil && *reason == conversation.AddressUnavailable:
	default:
		return conversation.Record{}, false
	}
	if !record.Valid() {
		return conversation.Record{}, false
	}
	return record, true
}
