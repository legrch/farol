package archive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// served are the methods over service, opened as boot does.
func served(t *testing.T, service *app.Service) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	Register(server, service)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.ArchiveServiceListProcedure, chatv1connect.ArchiveServiceReadProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// authority is a test double for the adapter's translation only. The real
// history authority, its physical qualification and its revocation are
// exercised on the native graph in boot/archivenative_test.go.
type authority struct{ closed bool }

func (a *authority) AdmitHistoryRead(context.Context) (capability.HistoryReadLease, error) {
	if a.closed {
		return nil, errors.New("chat_history_authority_unavailable")
	}
	return a, nil
}
func (a *authority) WithCurrent(_ context.Context, inspect func(capability.HistoryReadScope) error) error {
	if a.closed {
		return errors.New("chat_history_authority_unavailable")
	}
	return inspect(capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "recovery", OwnerID: "owner"})
}

type archiveStoreFixture struct {
	calls   int
	reply   *store.ArchivedReply
	listErr error
}

func (s *archiveStoreFixture) ListStoredReplies(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	s.calls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &store.ArchivePage{Entries: []store.ArchiveSummary{}}, nil
}
func (s *archiveStoreFixture) ReadStoredReply(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	s.calls++
	if s.reply != nil {
		return s.reply, nil
	}
	return nil, app.Unavailable
}
func TestArchiveIngressRejectsEffectsAuthorityFieldsAndInvalidSelections(t *testing.T) {
	store := &archiveStoreFixture{}
	a := &authority{}
	s, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "recovery"}, app.Dependencies{Authority: a, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	methods := served(t, s)
	for _, tc := range []struct{ method, body, operation string }{
		{"list", `{"after":""}`, "effect"},
		{"list", `{"after":"","ownerId":"other"}`, ""},
		{"list", `{"after":"../journal"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `","profileId":"other"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `"}`, "effect"},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("0", 64) + `"}`, ""},
	} {
		out, err := methods["chat.retired."+tc.method].Handle(context.Background(), envelope.Request{Body: json.RawMessage(tc.body), OperationID: tc.operation})
		if err != nil || out == nil || out.Status != "refused" || len(out.Data) != 0 || store.calls != 0 {
			t.Fatal("invalid query reached archive", out, err)
		}
	}
	out, err := methods["chat.retired.list"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{"after":""}`)})
	if err != nil || out.Status != "ok" || store.calls != 1 || wire.Validate("ChatArchivePage", out.Data) != nil || string(out.Data) != `{"observation":"stored_unconfirmed","entries":[],"next":"","unresolved":false}` {
		t.Fatal("unconfirmed empty observation not exact", out, err)
	}
	a.closed = true
	out, err = methods["chat.retired.list"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{"after":""}`)})
	if err != nil || out.Status != "refused" || len(out.Data) != 0 || store.calls != 1 {
		t.Fatal("closed authority reached archive", out, err)
	}
}

func TestArchiveWireRejectsPromotedProofsInBothResponseShapes(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../api/desktop/v1/fixtures/chat-archive.json")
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
			summary := store.ArchiveSummary{Key: strings.Repeat("a", 64), Digest: digest, ProfileID: "profile", OwnerID: "owner", BackendGeneration: "original", OperationID: "original-operation", ResultID: "stored-result", RecordedOutcome: "completed", Bytes: len(text)}
			store := &archiveStoreFixture{reply: &store.ArchivedReply{Summary: summary, Text: text}}
			a := &authority{}
			service, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "recovery"}, app.Dependencies{Authority: a, Store: store})
			if err != nil {
				t.Fatal(err)
			}
			query, _ := json.Marshal(wire.ChatArchiveReadRequest{Key: summary.Key, Digest: "01" + strings.Repeat("00", 31)})
			out, err := served(t, service)["chat.retired.read"].Handle(context.Background(), envelope.Request{Body: query})
			if err != nil || out.Status != "ok" || wire.Validate("ChatArchiveReply", out.Data) != nil {
				t.Fatal("literal retained text rejected", out, err)
			}
			var reply wire.ChatArchiveReply
			if json.Unmarshal(out.Data, &reply) != nil || reply.Text != text || int(reply.Summary.Bytes) != len(text) || reply.Observation != "stored_unconfirmed" {
				t.Fatal("retained bytes or provenance changed")
			}
		})
	}
	raw, err := os.ReadFile("../../../../../../api/desktop/v1/fixtures/chat-archive.json")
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
	invalid := envelope.Outcome{Status: "refused", Code: "invalid_ingress_request"}
	for _, tc := range []struct {
		name, method, body, operation string
		closed                        bool
		listErr                       error
		want                          envelope.Outcome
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
		{name: "list store failure", method: "list", body: `{"after":""}`, listErr: errors.New("disk"), want: envelope.Outcome{Status: "unavailable", Code: "CHAT_ARCHIVE_UNAVAILABLE"}, calls: 1},
		{name: "list closed authority", method: "list", body: `{"after":""}`, closed: true, want: envelope.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}},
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
		{name: "read zero digest", method: "read", body: read(`"digest":"` + strings.Repeat("0", 64) + `"`), want: envelope.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_INVALID"}},
		{name: "read zero digest closed", method: "read", body: read(`"digest":"` + strings.Repeat("0", 64) + `"`), closed: true, want: envelope.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_INVALID"}},
		{name: "read absent reply", method: "read", body: read(`"digest":"` + digest + `"`), want: envelope.Outcome{Status: "unavailable", Code: "CHAT_ARCHIVE_UNAVAILABLE"}, calls: 1},
		{name: "read closed authority", method: "read", body: read(`"digest":"` + digest + `"`), closed: true, want: envelope.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &archiveStoreFixture{listErr: tc.listErr}
			a := &authority{}
			s, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "recovery"}, app.Dependencies{Authority: a, Store: store})
			if err != nil {
				t.Fatal(err)
			}
			if tc.closed {
				a.closed = true
			}
			out, err := served(t, s)["chat.retired."+tc.method].Handle(context.Background(), envelope.Request{Body: json.RawMessage(tc.body), OperationID: tc.operation})
			if err != nil || out == nil || !reflect.DeepEqual(*out, tc.want) || store.calls != tc.calls {
				t.Fatalf("outcome %+v err %v calls %d, want %+v calls %d", out, err, store.calls, tc.want, tc.calls)
			}
		})
	}
}

func TestArchiveIngressMethodSetIsClosedAndConcurrent(t *testing.T) {
	a := &authority{}
	s, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "recovery"}, app.Dependencies{Authority: a, Store: &archiveStoreFixture{}})
	if err != nil {
		t.Fatal(err)
	}
	methods := served(t, s)
	if len(methods) != 2 || !methods["chat.retired.list"].Concurrent || !methods["chat.retired.read"].Concurrent {
		t.Fatal("retired archive method set changed", len(methods))
	}
}

// testGate is the dedicated per-owner serialization the composition injects.
type testGate struct{ sync.Mutex }

// countingArchive is a stored-reply archive that only counts its calls; the
// real authority in front of it is what this test exercises.
type countingArchive struct{ calls int }

func (s *countingArchive) ListStoredReplies(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	s.calls++
	return &store.ArchivePage{Entries: []store.ArchiveSummary{}}, nil
}
func (s *countingArchive) ReadStoredReply(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	s.calls++
	return nil, errors.New("absent")
}

// A closed history authority refuses a retired read through the Chat desktop
// adapter before the archive is touched, and keeps refusing afterwards.
func TestRetiredArchiveRefusesAfterHistoryAuthorityCloses(t *testing.T) {
	a, err := history.New(context.Background(), capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, new(testGate), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	store := &countingArchive{}
	service, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "current"}, app.Dependencies{Authority: a, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	methods := served(t, service)
	list := func() *envelope.Outcome {
		out, err := methods["chat.retired.list"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{"after":""}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := list(); out.Status != "ok" || store.calls != 1 {
		t.Fatal("open authority refused the retired archive", out)
	}
	a.Close()
	refused := envelope.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}
	for range 2 {
		if out := list(); !reflect.DeepEqual(*out, refused) || store.calls != 1 {
			t.Fatal("closed authority reached the archive", out, store.calls)
		}
	}
	read, _ := json.Marshal(map[string]string{"key": strings.Repeat("a", 64), "digest": strings.Repeat("a", 64)})
	if out, err := methods["chat.retired.read"].Handle(context.Background(), envelope.Request{Body: read}); err != nil || !reflect.DeepEqual(*out, refused) || store.calls != 1 {
		t.Fatal("closed authority read the archive", out, err)
	}
}

// recorded is an answer as the desktop gets it. A long one is kept by its digest.
type recorded struct {
	Status string `json:"status"`
	Code   string `json:"code"`
	Data   string `json:"data"`
	Asked  int    `json:"asked"` // how often the archive was asked
}

// query is one call; what is absent is as usual.
type query struct {
	method, body, operation string
	reply                   *store.ArchivedReply
	page                    *store.ArchivePage
	fail                    error
	closed, late, left      bool // the authority is closed, closes during the read, or the caller left before
}

// answering is an archive that answers what a query says.
type answering struct {
	query
	calls     int
	authority *authority
}

func (a *answering) ask() error {
	a.calls++
	a.authority.closed = a.authority.closed || a.late
	return a.fail
}

func (a *answering) ListStoredReplies(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	return a.page, a.ask()
}

func (a *answering) ReadStoredReply(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	return a.reply, a.ask()
}

func (q query) run(t *testing.T) recorded {
	t.Helper()
	a := &authority{closed: q.closed}
	held := &answering{query: q, authority: a}
	service, err := app.New(journal.Scope{ProfileID: "profile", BackendGeneration: "recovery"}, app.Dependencies{Authority: a, Store: held})
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	if q.left {
		leave()
	}
	out, err := served(t, service)["chat.retired."+q.method].Handle(ctx, envelope.Request{RequestID: "request", OperationID: q.operation, Body: json.RawMessage(q.body)})
	if err != nil {
		return recorded{Status: "unknown", Asked: held.calls}
	}
	got := recorded{Status: out.Status, Code: out.Code, Data: string(out.Data), Asked: held.calls}
	if len(got.Data) > 4096 {
		got.Data = fmt.Sprintf("sha256 %x of %d bytes", sha256.Sum256(out.Data), len(out.Data))
	}
	return got
}

// The answers in testdata are those of the handlers before the typed contract.
func TestTheAnswersAreTheRecordedOnes(t *testing.T) {
	key, digest := strings.Repeat("a", 64), "01"+strings.Repeat("00", 31)
	stored := func(n int, outcome, conversation, text string) *store.ArchivedReply {
		return &store.ArchivedReply{Text: text, Summary: store.ArchiveSummary{Key: fmt.Sprintf("%064x", n), Digest: [32]byte{1, 31: byte(n)}, ProfileID: "profile", OwnerID: "owner",
			BackendGeneration: "original", OperationID: "original-operation", ResultID: "stored-result", ConversationID: conversation, RecordedOutcome: outcome, Bytes: len(text)}}
	}
	page := func(count int, next string, unresolved bool) *store.ArchivePage {
		out := &store.ArchivePage{Entries: []store.ArchiveSummary{}, Next: next, Unresolved: unresolved}
		for n := range count {
			out.Entries = append(out.Entries, stored(n+1, []string{"completed", "refused", "failed", "cancelled", "unknown"}[n%5], []string{"", "conversation<&>\u2028é"}[n%2], strings.Repeat("x", n)).Summary)
		}
		return out
	}
	kept := func(text string) *store.ArchivedReply {
		out := stored(0, "completed", "conversation<&>\u2028é", text)
		out.Summary.Key, out.Summary.Digest = key, [32]byte{1}
		return out
	}
	list, read := `{"after":""}`, `{"key":"`+key+`","digest":"`+digest+`"}`
	cases := map[string]query{
		"list empty":             {method: "list", body: list, page: page(0, "", false)},
		"list unresolved":        {method: "list", body: list, page: page(5, "", true)},
		"list after a key":       {method: "list", body: `{"after":"` + strings.Repeat("0", 64) + `"}`, page: page(2, "", false)},
		"list full page":         {method: "list", body: list, page: page(32, fmt.Sprintf("%064x", 32), false)},
		"list too many":          {method: "list", body: list, page: page(33, "", false)},
		"list nothing":           {method: "list", body: list},
		"list failure":           {method: "list", body: list, fail: errors.New("private detail")},
		"list classified":        {method: "list", body: list, fail: app.Refused},
		"list closed":            {method: "list", body: list, page: page(1, "", false), closed: true},
		"list closed during":     {method: "list", body: list, page: page(1, "", false), late: true},
		"list caller left":       {method: "list", body: list, page: page(1, "", false), left: true},
		"list caller left wrong": {method: "list", body: `{}`, left: true},
		"list operation ID":      {method: "list", body: list, operation: "operation"},
		"read":                   {method: "read", body: read, reply: kept("first line\n<script>&\u2028\u0001</script> ✓")},
		"read empty":             {method: "read", body: read, reply: kept("")},
		"read longest":           {method: "read", body: read, reply: kept(strings.Repeat("<", 8192))},
		"read no text":           {method: "read", body: read, reply: kept("\xff")},
		"read another":           {method: "read", body: read, reply: stored(1, "completed", "", "text")},
		"read nothing":           {method: "read", body: read},
		"read failure":           {method: "read", body: read, fail: errors.New("private detail")},
		"read closed":            {method: "read", body: read, reply: kept("text"), closed: true},
		"read closed during":     {method: "read", body: read, reply: kept("text"), late: true},
		"read caller left":       {method: "read", body: read, reply: kept("text"), left: true},
		"read operation ID":      {method: "read", body: read, operation: "operation"},
		"read zero digest":       {method: "read", body: `{"key":"` + key + `","digest":"` + strings.Repeat("0", 64) + `"}`},
		"read snake case":        {method: "read", body: `{"key":"` + key + `","digest":"` + digest + `","owner_id":"other"}`},
		"read null":              {method: "read", body: `{"key":null,"digest":"` + digest + `"}`},
	}
	raw, err := os.ReadFile("testdata/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]recorded
	if err := json.Unmarshal(raw, &golden); err != nil || len(golden) != len(cases) {
		t.Errorf("%d cases and %d records: %v", len(cases), len(golden), err)
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			got := test.run(t)
			if want, ok := golden[name]; !ok || got != want {
				encoded, _ := json.Marshal(map[string]recorded{name: got})
				t.Errorf("record %v, want %+v\nGOT %s", ok, want, encoded)
			}
		})
	}
}

// Unlike the handler before the typed contract, which judged the digest first
// and refused: a caller that left before the method began is told so.
func TestACallerThatLeftIsToldSoOverAZeroDigest(t *testing.T) {
	got := query{method: "read", body: `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("0", 64) + `"}`, left: true}.run(t)
	if got != (recorded{Status: "unavailable", Code: "CHAT_ARCHIVE_UNAVAILABLE"}) {
		t.Fatalf("%+v", got)
	}
}
