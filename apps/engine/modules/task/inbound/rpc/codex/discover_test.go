package codex

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	discovercap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/discover"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestTheAnswerCarriesWhatWasProvenAndNothingElse(t *testing.T) {
	digest := strings.Repeat("a", 64)
	found := &answering{result: codex.Discovery{
		Searched: []string{"/a", "/b"},
		Candidates: []codex.Candidate{
			{
				Requested: "/a",
				Path:      "/c",
				Source:    codex.SourceHomebrew,
				Bytes:     7,
				Digest:    digest,
				Origin:    codex.SignedByOpenAI,
				Verdict:   codex.Offer,
			},
			codex.Refuse(codex.Place{
				Path:   "/b",
				Source: codex.SourceCodexApp,
			}, "/b", codex.SymlinkLoop),
		},
	}}
	outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
	want := `{"candidates":[{"requestedPath":"/a","path":"/c","source":"homebrew","bytes":"7","sha256":"` + digest + `","origin":"signed-by-openai","verdict":"offer"},` +
		`{"requestedPath":"/b","path":"/b","source":"codex-app","origin":"unknown","verdict":"refused","refusalReason":"symlink-loop"}],"searched":["/a","/b"]}`
	if outcome.Status != "ok" || string(outcome.Data) != want || wire.Validate("TaskCodexDiscoverResponse", outcome.Data) != nil {
		t.Fatal(outcome.Status, string(outcome.Data))
	}
}

func TestAnUnfinishedSearchSaysSo(t *testing.T) {
	found := &answering{result: codex.Discovery{Incomplete: true}}
	outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
	if outcome.Status != "ok" || string(outcome.Data) != `{"candidates":[],"searched":[],"incomplete":true}` {
		t.Fatal(outcome.Status, string(outcome.Data))
	}
}

func TestWhatCannotBeToldIsNotOffered(t *testing.T) {
	candidate := codex.Candidate{
		Requested: "/a",
		Path:      "/a",
		Source:    codex.SourceHomebrew,
		Bytes:     -1,
		Origin:    codex.UnknownOrigin,
		Verdict:   codex.OwnerChoice,
	}
	badPath, badSource := candidate, candidate
	badPath.Path, badSource.Source = "/a\xff", "elsewhere"
	for name, found := range map[string]*answering{
		"unbounded":    {err: discovercap.ErrUnbounded},
		"failure":      {err: errors.New("anything")},
		"not text":     {result: codex.Discovery{Candidates: []codex.Candidate{badPath}}},
		"bad searched": {result: codex.Discovery{Searched: []string{"\xff"}}},
		"open set":     {result: codex.Discovery{Candidates: []codex.Candidate{badSource}}},
	} {
		outcome := call(t, found, envelope.Request{Body: json.RawMessage(`{}`)})
		if outcome.Status != "unavailable" || outcome.Code != "CODEX_HOST_DISCOVERY_FAILED" || outcome.Data != nil {
			t.Error(name, outcome)
		}
	}
}
