package boot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/archive"
	"github.com/legrch/farol/transport/desktop"
)

type archiveStoreFixture struct {
	calls   int
	reply   *chatport.ArchivedReply
	listErr error
}

func (s *archiveStoreFixture) ListStoredReplies(context.Context, chatport.ArchiveListSelection) (*chatport.ArchivePage, error) {
	s.calls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &chatport.ArchivePage{Entries: []chatport.ArchiveSummary{}}, nil
}
func (s *archiveStoreFixture) ReadStoredReply(context.Context, chatport.ArchiveReadSelection) (*chatport.ArchivedReply, error) {
	s.calls++
	if s.reply != nil {
		return s.reply, nil
	}
	return nil, archive.Unavailable
}
func TestArchiveIngressRejectsEffectsAuthorityFieldsAndInvalidSelections(t *testing.T) {
	store := &archiveStoreFixture{}
	a, err := newHistoryReadAuthority(context.Background(), chatport.HistoryReadScope{ProfileID: "profile", BackendGeneration: "recovery", OwnerID: "owner"}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	s, err := archive.New(chatport.JournalScope{ProfileID: "profile", BackendGeneration: "recovery"}, archive.Dependencies{Authority: a, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	methods := chatArchiveMethods(s)
	for _, tc := range []struct{ method, body, operation string }{
		{"list", `{"after":""}`, "effect"},
		{"list", `{"after":"","ownerId":"other"}`, ""},
		{"list", `{"after":"../journal"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `","profileId":"other"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `"}`, "effect"},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("0", 64) + `"}`, ""},
	} {
		out, err := methods["chat.archive."+tc.method].Handle(context.Background(), desktop.Request{Body: json.RawMessage(tc.body), OperationID: tc.operation})
		if err != nil || out == nil || out.Status != "refused" || len(out.Data) != 0 || store.calls != 0 {
			t.Fatal("invalid query reached archive", out, err)
		}
	}
	out, err := methods["chat.archive.list"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{"after":""}`)})
	if err != nil || out.Status != "ok" || store.calls != 1 || wire.Validate("ChatArchivePage", out.Data) != nil || string(out.Data) != `{"observation":"stored_unconfirmed","entries":[],"next":"","unresolved":false}` {
		t.Fatal("unconfirmed empty observation not exact", out, err)
	}
	a.close()
	out, err = methods["chat.archive.list"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{"after":""}`)})
	if err != nil || out.Status != "refused" || len(out.Data) != 0 || store.calls != 1 {
		t.Fatal("closed authority reached archive", out, err)
	}
}

func TestArchiveWireRejectsPromotedProofsInBothResponseShapes(t *testing.T) {
	raw, err := os.ReadFile("../api/desktop/v1/fixtures/chat-archive.json")
	if err != nil || wire.Validate("ChatArchiveReply", raw) != nil {
		t.Fatal("invalid synthetic archive fixture", err)
	}
	for _, kind := range []string{"provenance", "outcome", "ack", "complete", "owner"} {
		var value map[string]any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "provenance":
			value["observation"] = "completed"
		case "outcome":
			value["summary"].(map[string]any)["recordedOutcome"] = "accepted"
		case "ack":
			value["acknowledged"] = true
		case "complete":
			value["complete"] = true
		case "owner":
			value["ownerId"] = "other"
		}
		changed, err := json.Marshal(value)
		if err != nil || wire.Validate("ChatArchiveReply", changed) == nil {
			t.Fatal("promoted archive proof accepted", kind, err)
		}
	}
	if wire.Validate("ChatHistoryResult", raw) == nil {
		t.Fatal("archive DTO became accepted historical result")
	}
}

func TestArchiveIngressPreservesEmptyMultilineAndMaximumStoredText(t *testing.T) {
	for _, text := range []string{"", "first line\n<script>plain text</script> ✓", strings.Repeat("x", 8192), strings.Repeat("✓", 2730) + "ab"} {
		t.Run(strconv.Itoa(len(text)), func(t *testing.T) {
			digest := [32]byte{1}
			summary := chatport.ArchiveSummary{Key: strings.Repeat("a", 64), Digest: digest, ProfileID: "profile", OwnerID: "owner", BackendGeneration: "original", OperationID: "original-operation", ResultID: "stored-result", RecordedOutcome: "completed", Bytes: len(text)}
			store := &archiveStoreFixture{reply: &chatport.ArchivedReply{Summary: summary, Text: text}}
			a, err := newHistoryReadAuthority(context.Background(), chatport.HistoryReadScope{ProfileID: "profile", BackendGeneration: "recovery", OwnerID: "owner"}, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			service, err := archive.New(chatport.JournalScope{ProfileID: "profile", BackendGeneration: "recovery"}, archive.Dependencies{Authority: a, Store: store})
			if err != nil {
				t.Fatal(err)
			}
			query, _ := json.Marshal(wire.ChatArchiveReadRequest{Key: summary.Key, Digest: "01" + strings.Repeat("00", 31)})
			out, err := chatArchiveMethods(service)["chat.archive.read"].Handle(context.Background(), desktop.Request{Body: query})
			if err != nil || out.Status != "ok" || wire.Validate("ChatArchiveReply", out.Data) != nil {
				t.Fatal("literal retained text rejected", out, err)
			}
			var reply wire.ChatArchiveReply
			if json.Unmarshal(out.Data, &reply) != nil || reply.Text != text || int(reply.Summary.Bytes) != len(text) || reply.Observation != "stored_unconfirmed" {
				t.Fatal("retained bytes or provenance changed")
			}
		})
	}
	raw, err := os.ReadFile("../api/desktop/v1/fixtures/chat-archive.json")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		t.Fatal("fixture decode")
	}
	value["text"] = strings.Repeat("x", 8193)
	raw, err = json.Marshal(value)
	if err != nil || wire.Validate("ChatArchiveReply", raw) == nil {
		t.Fatal("oversized stored text accepted")
	}
}

// The exact outcome of every refused or unavailable query is part of the
// desktop contract: status, code, no data and no store call before refusal.
func TestArchiveIngressOutcomesAreExact(t *testing.T) {
	key, digest := strings.Repeat("a", 64), strings.Repeat("a", 64)
	read := func(body string) string { return `{"key":"` + key + `",` + body + `}` }
	invalid := desktop.Outcome{Status: "refused", Code: "invalid_ingress_request"}
	for _, tc := range []struct {
		name, method, body, operation string
		closed                        bool
		listErr                       error
		want                          desktop.Outcome
		calls                         int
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
		{name: "list store failure", method: "list", body: `{"after":""}`, listErr: errors.New("disk"), want: desktop.Outcome{Status: "unavailable", Code: "CHAT_ARCHIVE_UNAVAILABLE"}, calls: 1},
		{name: "list closed authority", method: "list", body: `{"after":""}`, closed: true, want: desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}},
		{name: "read operation id", method: "read", body: read(`"digest":"` + digest + `"`), operation: "effect", want: invalid},
		{name: "read uppercase digest", method: "read", body: read(`"digest":"` + strings.ToUpper(digest) + `"`), want: invalid},
		{name: "read 63 hex", method: "read", body: read(`"digest":"` + digest[:63] + `"`), want: invalid},
		{name: "read 65 hex", method: "read", body: read(`"digest":"` + digest + `a"`), want: invalid},
		{name: "read 31 bytes", method: "read", body: read(`"digest":"` + digest[:62] + `"`), want: invalid},
		{name: "read 33 bytes", method: "read", body: read(`"digest":"` + digest + `aa"`), want: invalid},
		{name: "read non hex", method: "read", body: read(`"digest":"zz` + digest[2:] + `"`), want: invalid},
		{name: "read unknown field", method: "read", body: read(`"digest":"` + digest + `","profileId":"other"`), want: invalid},
		{name: "read duplicate key", method: "read", body: `{"key":"` + key + `","key":"` + key + `","digest":"` + digest + `"}`, want: invalid},
		{name: "read short key", method: "read", body: `{"key":"short","digest":"` + digest + `"}`, want: invalid},
		{name: "read missing digest", method: "read", body: `{"key":"` + key + `"}`, want: invalid},
		{name: "read zero digest", method: "read", body: read(`"digest":"` + strings.Repeat("0", 64) + `"`), want: desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_INVALID"}},
		{name: "read zero digest closed", method: "read", body: read(`"digest":"` + strings.Repeat("0", 64) + `"`), closed: true, want: desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_INVALID"}},
		{name: "read absent reply", method: "read", body: read(`"digest":"` + digest + `"`), want: desktop.Outcome{Status: "unavailable", Code: "CHAT_ARCHIVE_UNAVAILABLE"}, calls: 1},
		{name: "read closed authority", method: "read", body: read(`"digest":"` + digest + `"`), closed: true, want: desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &archiveStoreFixture{listErr: tc.listErr}
			a, err := newHistoryReadAuthority(context.Background(), chatport.HistoryReadScope{ProfileID: "profile", BackendGeneration: "recovery", OwnerID: "owner"}, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			s, err := archive.New(chatport.JournalScope{ProfileID: "profile", BackendGeneration: "recovery"}, archive.Dependencies{Authority: a, Store: store})
			if err != nil {
				t.Fatal(err)
			}
			if tc.closed {
				a.close()
			}
			out, err := chatArchiveMethods(s)["chat.archive."+tc.method].Handle(context.Background(), desktop.Request{Body: json.RawMessage(tc.body), OperationID: tc.operation})
			if err != nil || out == nil || !reflect.DeepEqual(*out, tc.want) || store.calls != tc.calls {
				t.Fatalf("outcome %+v err %v calls %d, want %+v calls %d", out, err, store.calls, tc.want, tc.calls)
			}
		})
	}
}

func TestArchiveIngressMethodSetIsClosedAndConcurrent(t *testing.T) {
	a, err := newHistoryReadAuthority(context.Background(), chatport.HistoryReadScope{ProfileID: "profile", BackendGeneration: "recovery", OwnerID: "owner"}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	s, err := archive.New(chatport.JournalScope{ProfileID: "profile", BackendGeneration: "recovery"}, archive.Dependencies{Authority: a, Store: &archiveStoreFixture{}})
	if err != nil {
		t.Fatal(err)
	}
	methods := retiredArchiveMethods(s)
	if len(methods) != 2 || !methods["chat.retired.list"].Concurrent || !methods["chat.retired.read"].Concurrent {
		t.Fatal("retired archive method set changed", len(methods))
	}
}
