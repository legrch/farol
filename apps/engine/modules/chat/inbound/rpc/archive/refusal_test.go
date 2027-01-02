package archive

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/envelope"
)

// The exact outcome of every refused or unavailable query is part of the
// desktop contract: status, code, no data and no store call before refusal.
func TestArchiveIngressOutcomesAreExact(t *testing.T) {
	key, digest := strings.Repeat("a", 64), strings.Repeat("a", 64)
	read := func(body string) string { return `{"key":"` + key + `",` + body + `}` }
	invalid := envelope.Outcome{
		Status: "refused",
		Code:   "invalid_ingress_request",
	}
	for _, tc := range []struct {
		name      string
		method    string
		body      string
		operation string
		closed    bool
		listErr   error
		want      envelope.Outcome
		calls     int
	}{
		{name: "list operation id", method: "list", body: `{"after":""}`, operation: "effect", want: invalid},
		{name: "list duplicate key", method: "list", body: `{"after":"","after":""}`, want: invalid},
		{name: "list unknown field", method: "list", body: `{"after":"","ownerId":"other"}`, want: invalid},
		{name: "list path cursor", method: "list", body: `{"after":"../journal"}`, want: invalid},
		{name: "list wrong type", method: "list", body: `{"after":1}`, want: invalid},
		{name: "list trailing json", method: "list", body: `{"after":""} {}`, want: invalid},
		{name: "list uppercase cursor", method: "list", body: `{"after":"` + strings.Repeat("A", 64) + `"}`, want: invalid},
		{name: "list short cursor", method: "list", body: `{"after":"` + strings.Repeat("a", 63) + `"}`, want: invalid},
		{name: "list missing field", method: "list", body: `{}`, want: invalid},
		{name: "list array", method: "list", body: `[]`, want: invalid},
		{name: "list empty body", method: "list", body: ``, want: invalid},
		{
			name:    "list store failure",
			method:  "list",
			body:    `{"after":""}`,
			listErr: errors.New("disk"),
			want: envelope.Outcome{
				Status: "unavailable",
				Code:   "CHAT_ARCHIVE_UNAVAILABLE",
			},
			calls: 1,
		},
		{
			name:   "list closed authority",
			method: "list",
			body:   `{"after":""}`,
			closed: true,
			want: envelope.Outcome{
				Status: "refused",
				Code:   "CHAT_ARCHIVE_REFUSED",
			},
		},
		{
			name:      "read operation id",
			method:    "read",
			body:      read(`"digest":"` + digest + `"`),
			operation: "effect",
			want:      invalid,
		},
		{
			name:   "read uppercase digest",
			method: "read",
			body:   read(`"digest":"` + strings.ToUpper(digest) + `"`),
			want:   invalid,
		},
		{name: "read 63 hex", method: "read", body: read(`"digest":"` + digest[:63] + `"`), want: invalid},
		{name: "read 65 hex", method: "read", body: read(`"digest":"` + digest + `a"`), want: invalid},
		{name: "read 31 bytes", method: "read", body: read(`"digest":"` + digest[:62] + `"`), want: invalid},
		{name: "read 33 bytes", method: "read", body: read(`"digest":"` + digest + `aa"`), want: invalid},
		{name: "read non hex", method: "read", body: read(`"digest":"zz` + digest[2:] + `"`), want: invalid},
		{
			name:   "read unknown field",
			method: "read",
			body:   read(`"digest":"` + digest + `","profileId":"other"`),
			want:   invalid,
		},
		{
			name:   "read duplicate key",
			method: "read",
			body:   `{"key":"` + key + `","key":"` + key + `","digest":"` + digest + `"}`,
			want:   invalid,
		},
		{name: "read short key", method: "read", body: `{"key":"short","digest":"` + digest + `"}`, want: invalid},
		{name: "read missing digest", method: "read", body: `{"key":"` + key + `"}`, want: invalid},
		{
			name:   "read zero digest",
			method: "read",
			body:   read(`"digest":"` + strings.Repeat("0", 64) + `"`),
			want: envelope.Outcome{
				Status: "refused",
				Code:   "CHAT_ARCHIVE_INVALID",
			},
		},
		{
			name:   "read zero digest closed",
			method: "read",
			body:   read(`"digest":"` + strings.Repeat("0", 64) + `"`),
			closed: true,
			want: envelope.Outcome{
				Status: "refused",
				Code:   "CHAT_ARCHIVE_INVALID",
			},
		},
		{
			name:   "read absent reply",
			method: "read",
			body:   read(`"digest":"` + digest + `"`),
			want: envelope.Outcome{
				Status: "unavailable",
				Code:   "CHAT_ARCHIVE_UNAVAILABLE",
			},
			calls: 1,
		},
		{
			name:   "read closed authority",
			method: "read",
			body:   read(`"digest":"` + digest + `"`),
			closed: true,
			want: envelope.Outcome{
				Status: "refused",
				Code:   "CHAT_ARCHIVE_REFUSED",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &archiveStoreFixture{listErr: tc.listErr}
			a := &authority{}
			s, err := archivesvc.New(journal.Scope{
				ProfileID:         "profile",
				BackendGeneration: "recovery",
			}, archivesvc.Deps{
				Authority: a,
				Store:     store,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.closed {
				a.closed = true
			}
			out, err := served(t, s)["chat.retired."+tc.method].Handle(context.Background(), envelope.Request{
				Body:        json.RawMessage(tc.body),
				OperationID: tc.operation,
			})
			if err != nil || out == nil || !reflect.DeepEqual(*out, tc.want) || store.calls != tc.calls {
				t.Fatalf("outcome %+v err %v calls %d, want %+v calls %d", out, err, store.calls, tc.want, tc.calls)
			}
		})
	}
}
