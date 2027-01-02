package archive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// served are the methods over service, opened as boot does.
func served(t *testing.T, service *archivesvc.Service) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(service).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.ArchiveServiceListProcedure, chatv1connect.ArchiveServiceReadProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// authority is a test double for the adapter's translation only. The real
// history authority, its physical qualification and its revocation are
// exercised on the native graph in boot/archivenative_test.go.
type authority struct {
	closed bool
}

func (a *authority) AdmitHistoryRead(context.Context) (capabilityport.HistoryReadLease, error) {
	if a.closed {
		return nil, errors.New("chat_history_authority_unavailable")
	}
	return a, nil
}

func (a *authority) WithCurrent(_ context.Context, inspect func(capabilityport.HistoryReadScope) error) error {
	if a.closed {
		return errors.New("chat_history_authority_unavailable")
	}
	return inspect(capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "recovery",
		OwnerID:           "owner",
	})
}

type archiveStoreFixture struct {
	calls   int
	reply   *repoport.ArchivedReply
	listErr error
}

func (s *archiveStoreFixture) ListStoredReplies(context.Context, repoport.ArchiveListSelection) (*repoport.ArchivePage, error) {
	s.calls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &repoport.ArchivePage{Entries: []repoport.ArchiveSummary{}}, nil
}

func (s *archiveStoreFixture) ReadStoredReply(context.Context, repoport.ArchiveReadSelection) (*repoport.ArchivedReply, error) {
	s.calls++
	if s.reply != nil {
		return s.reply, nil
	}
	return nil, archivesvc.Unavailable
}

func TestArchiveIngressRejectsEffectsAuthorityFieldsAndInvalidSelections(t *testing.T) {
	store := &archiveStoreFixture{}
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
	methods := served(t, s)
	for _, tc := range []struct {
		method    string
		body      string
		operation string
	}{
		{"list", `{"after":""}`, "effect"},
		{"list", `{"after":"","ownerId":"other"}`, ""},
		{"list", `{"after":"../journal"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `","profileId":"other"}`, ""},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("a", 64) + `"}`, "effect"},
		{"read", `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("0", 64) + `"}`, ""},
	} {
		out, err := methods["chat.retired."+tc.method].Handle(context.Background(), envelope.Request{
			Body:        json.RawMessage(tc.body),
			OperationID: tc.operation,
		})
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

func TestArchiveIngressMethodSetIsClosedAndConcurrent(t *testing.T) {
	a := &authority{}
	s, err := archivesvc.New(journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "recovery",
	}, archivesvc.Deps{
		Authority: a,
		Store:     &archiveStoreFixture{},
	})
	if err != nil {
		t.Fatal(err)
	}
	methods := served(t, s)
	if len(methods) != 2 || !methods["chat.retired.list"].Concurrent || !methods["chat.retired.read"].Concurrent {
		t.Fatal("retired archive method set changed", len(methods))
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
	method    string
	body      string
	operation string
	reply     *repoport.ArchivedReply
	page      *repoport.ArchivePage
	fail      error
	closed    bool
	late      bool
	left      bool // the authority is closed, closes during the read, or the caller left before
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

func (a *answering) ListStoredReplies(context.Context, repoport.ArchiveListSelection) (*repoport.ArchivePage, error) {
	return a.page, a.ask()
}

func (a *answering) ReadStoredReply(context.Context, repoport.ArchiveReadSelection) (*repoport.ArchivedReply, error) {
	return a.reply, a.ask()
}

func (q query) run(t *testing.T) recorded {
	t.Helper()
	a := &authority{closed: q.closed}
	held := &answering{
		query:     q,
		authority: a,
	}
	service, err := archivesvc.New(journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "recovery",
	}, archivesvc.Deps{
		Authority: a,
		Store:     held,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	if q.left {
		leave()
	}
	out, err := served(t, service)["chat.retired."+q.method].Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: q.operation,
		Body:        json.RawMessage(q.body),
	})
	if err != nil {
		return recorded{
			Status: "unknown",
			Asked:  held.calls,
		}
	}
	got := recorded{
		Status: out.Status,
		Code:   out.Code,
		Data:   string(out.Data),
		Asked:  held.calls,
	}
	if len(got.Data) > 4096 {
		got.Data = fmt.Sprintf("sha256 %x of %d bytes", sha256.Sum256(out.Data), len(out.Data))
	}
	return got
}

// The answers in testdata are those of the handlers before the typed contract.
func TestTheAnswersAreTheRecordedOnes(t *testing.T) {
	key, digest := strings.Repeat("a", 64), "01"+strings.Repeat("00", 31)
	stored := func(n int, outcome, conversation, text string) *repoport.ArchivedReply {
		return &repoport.ArchivedReply{
			Text: text,
			Summary: repoport.ArchiveSummary{
				Key:               fmt.Sprintf("%064x", n),
				Digest:            [32]byte{1, 31: byte(n)},
				ProfileID:         "profile",
				OwnerID:           "owner",
				BackendGeneration: "original",
				OperationID:       "original-operation",
				ResultID:          "stored-result",
				ConversationID:    conversation,
				RecordedOutcome:   outcome,
				Bytes:             len(text),
			},
		}
	}
	page := func(count int, next string, unresolved bool) *repoport.ArchivePage {
		out := &repoport.ArchivePage{
			Entries:    []repoport.ArchiveSummary{},
			Next:       next,
			Unresolved: unresolved,
		}
		for n := range count {
			out.Entries = append(out.Entries, stored(n+1, []string{"completed", "refused", "failed", "cancelled", "unknown"}[n%5], []string{"", "conversation<&>\u2028é"}[n%2], strings.Repeat("x", n)).Summary)
		}
		return out
	}
	kept := func(text string) *repoport.ArchivedReply {
		out := stored(0, "completed", "conversation<&>\u2028é", text)
		out.Summary.Key, out.Summary.Digest = key, [32]byte{1}
		return out
	}
	list, read := `{"after":""}`, `{"key":"`+key+`","digest":"`+digest+`"}`
	cases := map[string]query{
		"list empty":      {method: "list", body: list, page: page(0, "", false)},
		"list unresolved": {method: "list", body: list, page: page(5, "", true)},
		"list after a key": {
			method: "list",
			body:   `{"after":"` + strings.Repeat("0", 64) + `"}`,
			page:   page(2, "", false),
		},
		"list full page":         {method: "list", body: list, page: page(32, fmt.Sprintf("%064x", 32), false)},
		"list too many":          {method: "list", body: list, page: page(33, "", false)},
		"list nothing":           {method: "list", body: list},
		"list failure":           {method: "list", body: list, fail: errors.New("private detail")},
		"list classified":        {method: "list", body: list, fail: archivesvc.Refused},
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
		"read snake case": {
			method: "read",
			body:   `{"key":"` + key + `","digest":"` + digest + `","owner_id":"other"}`,
		},
		"read null": {method: "read", body: `{"key":null,"digest":"` + digest + `"}`},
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
