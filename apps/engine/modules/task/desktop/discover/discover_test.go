package discover

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type answering struct {
	result *app.DiscoverResult
	err    error
	looked int
}

func (a *answering) Discover(context.Context, app.DiscoverQuery) (*app.DiscoverResult, error) {
	a.looked++
	return a.result, a.err
}

func call(t *testing.T, discovery Discovery, request envelope.Request) *envelope.Outcome {
	t.Helper()
	methods := Methods(discovery)
	method := methods["task.codex.discover"]
	if len(methods) != 1 || !method.Concurrent {
		t.Fatal("the one read must run beside the other calls")
	}
	outcome, err := method.Handle(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestTheAnswerCarriesWhatWasProvenAndNothingElse(t *testing.T) {
	digest := strings.Repeat("a", 64)
	found := &answering{result: &app.DiscoverResult{Searched: []string{"/a", "/b"}, Candidates: []codex.Candidate{
		{Requested: "/a", Path: "/c", Source: codex.SourceHomebrew, Bytes: 7, Digest: digest, Origin: codex.SignedByOpenAI, Verdict: codex.Offer},
		codex.Refuse(codex.Place{Path: "/b", Source: codex.SourceCodexApp}, "/b", codex.SymlinkLoop),
	}}}
	outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
	want := `{"candidates":[{"requestedPath":"/a","path":"/c","source":"homebrew","bytes":"7","sha256":"` + digest + `","origin":"signed-by-openai","verdict":"offer"},` +
		`{"requestedPath":"/b","path":"/b","source":"codex-app","origin":"unknown","verdict":"refused","refusalReason":"symlink-loop"}],"searched":["/a","/b"]}`
	if outcome.Status != "ok" || string(outcome.Data) != want || wire.Validate("TaskCodexDiscoverResponse", outcome.Data) != nil {
		t.Fatal(outcome.Status, string(outcome.Data))
	}
}

func TestAnUnfinishedSearchSaysSo(t *testing.T) {
	found := &answering{result: &app.DiscoverResult{Incomplete: true}}
	outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
	if outcome.Status != "ok" || string(outcome.Data) != `{"candidates":[],"searched":[],"incomplete":true}` {
		t.Fatal(outcome.Status, string(outcome.Data))
	}
}

func TestAReadWithAPathOrAnEffectIsRefusedBeforeLooking(t *testing.T) {
	found := &answering{}
	for _, request := range []envelope.Request{
		{Body: json.RawMessage(`{"path":"/tmp/codex"}`)},
		{Body: json.RawMessage(`{}`), OperationID: "effect"},
	} {
		if outcome := call(t, found, request); outcome.Status != "refused" {
			t.Fatal(outcome)
		}
	}
	if found.looked != 0 {
		t.Fatal("looked for a refused request")
	}
}

func TestWhatCannotBeToldIsNotOffered(t *testing.T) {
	candidate := codex.Candidate{Requested: "/a", Path: "/a", Source: codex.SourceHomebrew, Bytes: -1, Origin: codex.UnknownOrigin, Verdict: codex.OwnerChoice}
	badPath, badSource := candidate, candidate
	badPath.Path, badSource.Source = "/a\xff", "elsewhere"
	for name, found := range map[string]*answering{
		"unbounded":    {err: app.ErrUnbounded},
		"failure":      {err: errors.New("anything")},
		"not text":     {result: &app.DiscoverResult{Candidates: []codex.Candidate{badPath}}},
		"bad searched": {result: &app.DiscoverResult{Searched: []string{"\xff"}}},
		"open set":     {result: &app.DiscoverResult{Candidates: []codex.Candidate{badSource}}},
	} {
		outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
		if outcome.Status != "unavailable" || outcome.Code != "CODEX_HOST_DISCOVERY_FAILED" || outcome.Data != nil {
			t.Error(name, outcome)
		}
	}
}
