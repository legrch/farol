package settings

import (
	"bytes"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestInspectOffline(t *testing.T) {
	doc, err := document.Default(folderID)
	if err != nil {
		t.Fatal(err)
	}
	routed := doc.With("nativeHosts.taskRoute", route(t, "1"))
	type example struct {
		name string
		raw  []byte
		want int64
		has  bool
		bad  bool
	}
	tests := []example{
		{name: "default", raw: document.File(doc)},
		{name: "saved task route", raw: document.File(routed), want: 1791104400000, has: true},
		{name: "unsafe expiry", raw: document.File(routed.With("nativeHosts.taskRoute.expiresAt", float64(9007199254740992))), bad: true},
		{name: "malformed settings", raw: []byte(`{"schema":1}`), bad: true},
		{name: "invalid JSON", raw: []byte(`{`), bad: true},
		{name: "empty", bad: true},
		{name: "invalid UTF-8", raw: []byte{0xff}, bad: true},
		{name: "too large", raw: bytes.Repeat([]byte(" "), 256*1024+1), bad: true},
	}
	pendingValue, err := document.Decode([]byte(`{"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"00000000-0000-4000-8000-000000000002","relativePath":"file.txt","computerGeneration":1,"submittedAt":"2026-10-04T09:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	pending := doc.With("computer.pendingEdit", pendingValue)
	if _, err := document.Read(document.File(pending)); err != nil {
		t.Fatalf("pending fixture: %v", err)
	}
	tests = append(tests, example{name: "pending edit", raw: document.File(pending), bad: true})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := InspectOffline(tt.raw)
			if (err != nil) != tt.bad {
				t.Fatalf("error = %v, want bad %v", err, tt.bad)
			}
			if (got != nil) != tt.has {
				t.Fatalf("expiry = %v, want present %v", got, tt.has)
			}
			if got != nil && *got != tt.want {
				t.Fatalf("expiry = %d, want %d", *got, tt.want)
			}
		})
	}
}
