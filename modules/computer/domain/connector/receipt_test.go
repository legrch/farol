package connector

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReceiptTextIsSpelledInTheSchemaOrder(t *testing.T) {
	sum := strings.Repeat("a", 64)
	members := map[string]string{
		"ownerId": `"owner"`, "sessionId": `"s <&> ` + "\u2028" + `"`, "taskId": `"task"`, "taskEpoch": "0",
		"participantId": `"p"`, "turnId": `"turn"`, "generation": "3", "schema": "1",
		"challengeSha256": `"` + sum + `"`, "callIdSha256": `"` + sum + `"`, "workspaceId": `"w"`,
		"operation": `"workspace.list"`, "entryCount": "500", "truncated": "false",
		"recordedAt": `"2026-10-04T09:00:00.000Z"`,
	}
	write := func(changed map[string]string) []byte {
		var out []string
		// The file may hold the members in any order.
		for _, name := range []string{"recordedAt", "truncated", "entryCount", "operation", "workspaceId", "callIdSha256",
			"challengeSha256", "schema", "generation", "turnId", "participantId", "taskEpoch", "taskId", "sessionId", "ownerId", "extra"} {
			value, given := changed[name]
			if !given {
				value = members[name]
			}
			if value != "" {
				out = append(out, `"`+name+`": `+value)
			}
		}
		return []byte("{\n  " + strings.Join(out, ",\n  ") + "\n}\n")
	}
	got, ok := ReceiptText(write(nil))
	want := `{"ownerId":"owner","sessionId":"s <&> ` + "\u2028" + `","taskId":"task","taskEpoch":0,"participantId":"p","turnId":"turn","generation":3,"schema":1,"challengeSha256":"` +
		sum + `","callIdSha256":"` + sum + `","workspaceId":"w","operation":"workspace.list","entryCount":500,"truncated":false,"recordedAt":"2026-10-04T09:00:00.000Z"}`
	if !ok || string(got) != want {
		t.Fatalf("%v %s", ok, got)
	}
	for name, change := range map[string]map[string]string{
		"missing":     {"turnId": ""},
		"extra":       {"extra": "1"},
		"empty name":  {"ownerId": `""`},
		"long name":   {"ownerId": `"` + strings.Repeat("😀", 61) + `"`},
		"fraction":    {"generation": "1.5"},
		"negative":    {"taskEpoch": "-1"},
		"schema":      {"schema": "2"},
		"operation":   {"operation": `"workspace.read"`},
		"entries":     {"entryCount": "501"},
		"truncated":   {"truncated": "0"},
		"sum":         {"callIdSha256": `"x"`},
		"local time":  {"recordedAt": `"2026-10-04T09:00:00+00:00"`},
		"short time":  {"recordedAt": `"2026-10-04T09:00:00Z"`},
		"comma time":  {"recordedAt": `"2026-10-04T09:00:00,000Z"`},
		"not a sum":   {"challengeSha256": "1"},
		"null member": {"workspaceId": "null"},
	} {
		if _, ok := ReceiptText(write(change)); ok {
			t.Error(name, "was read")
		}
	}
	for _, text := range []string{"", "[]", "{", "null"} {
		if _, ok := ReceiptText([]byte(text)); ok {
			t.Error(text, "was read")
		}
	}
}

func TestReceiptTextCountsUnitsAsTheDesktopDoes(t *testing.T) {
	sum := strings.Repeat("a", 64)
	receipt := func(task string) []byte {
		return []byte(`{"ownerId":"o","sessionId":"s","taskId":"` + task + `","taskEpoch":0,"participantId":"p",` +
			`"turnId":"t","generation":0,"schema":1,"challengeSha256":"` + sum + `","callIdSha256":"` + sum +
			`","workspaceId":"w","operation":"workspace.list","entryCount":0,"truncated":true,` +
			`"recordedAt":"2026-10-04T09:00:00.000Z"}`)
	}
	long := strings.Repeat("a", 119)
	// An escaped lone surrogate is one unit, and bytes that are not UTF-8 read
	// as replacement characters.
	for task, want := range map[string]bool{
		long + `\ud800`: true, long + `a\ud800`: false, "a\xff\xe2\x82": true,
	} {
		spelled, ok := ReceiptText(receipt(task))
		if ok != want || ok && !utf8.Valid(spelled) {
			t.Error(task, ok, string(spelled))
		}
	}
}
