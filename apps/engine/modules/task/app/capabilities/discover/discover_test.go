package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func view(result codex.Discovery) any {
	candidates := []map[string]any{}
	for _, c := range result.Candidates {
		row := map[string]any{"requestedPath": c.Requested, "path": c.Path, "source": string(c.Source), "origin": string(c.Origin), "verdict": string(c.Verdict)}
		if c.Bytes >= 0 {
			row["bytes"] = c.Bytes
		}
		if c.Digest != "" {
			row["sha256"] = c.Digest
		}
		if c.Refusal != "" {
			row["refusalReason"] = string(c.Refusal)
		}
		candidates = append(candidates, row)
	}
	raw, _ := json.Marshal(map[string]any{"candidates": candidates, "searched": result.Searched})
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

// The one difference from the desktop: a matched requirement without an intact
// signature is no longer offered.
const stricter = "signature verified=false trusted=true "

func TestDiscoverReplaysTheDesktopsDecisions(t *testing.T) {
	raw, err := os.ReadFile("testdata/decisions.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Home      string     `json:"home"`
		Scenarios []scenario `json:"scenarios"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || len(fixture.Scenarios) < 30 {
		t.Fatal(err, len(fixture.Scenarios))
	}
	narrowed := 0
	for _, s := range fixture.Scenarios {
		result, err := searcher(places(fixture.Home, s.Arch), &recorded{s: s, read: map[string]int{}}).Discover(context.Background())
		if err != nil {
			t.Fatal(s.Name, err)
		}
		got, want := view(result), s.Expect
		if strings.HasPrefix(s.Name, stricter) {
			narrowed++
			candidate := want.(map[string]any)["candidates"].([]any)[0].(map[string]any)
			if candidate["verdict"] != "offer" {
				t.Fatal(s.Name, "no longer a difference")
			}
			candidate["verdict"], candidate["origin"] = "needs-owner-choice", "unknown"
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %v\nwant %v", s.Name, got, want)
		}
	}
	if narrowed != 3 {
		t.Fatal(narrowed)
	}
}

// moved leads elsewhere once the signature was asked.
type moved struct{ *recorded }

func (m moved) Resolve(name string) (string, codex.Refusal) {
	if m.asked > 0 {
		return "/elsewhere", ""
	}
	return m.recorded.Resolve(name)
}

func TestDiscoverRefusesANameThatMovedUnderTheSignature(t *testing.T) {
	r := one(signed)
	s := New(Dependencies{Places: places("", "x86"), Files: moved{r}, Signatures: r, WithTimeout: context.WithTimeout})
	result, err := s.Discover(context.Background())
	if err != nil || len(result.Candidates) != 1 || result.Candidates[0].Refusal != codex.Changed || result.Candidates[0].Verdict != codex.Refused {
		t.Fatal(result, err)
	}
}

// hanging ends a bound instead of answering about "/slow".
type hanging struct {
	*recorded
	end func()
}

func (h hanging) Inspect(ctx context.Context, path string) codex.Inspection {
	answer := h.recorded.Inspect(ctx, path)
	if path == "/slow" {
		h.end()
	}
	return answer
}

func TestDiscoverKeepsWhatItFinishedWhenTheTimeEnds(t *testing.T) {
	r, c := slow(), &clocks{}
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: hanging{r, func() { c.cancels[0]() }}, WithTimeout: c.with})
	result, err := s.Discover(context.Background())
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || r.read["/last"] != 0 {
		t.Fatal(result, err, r.read)
	}
	if c.bounds[0] != budget || c.bounds[1] != candidateBudget || budget >= 30*time.Second || candidateBudget >= budget {
		t.Fatal(c.bounds)
	}
}

func TestDiscoverLeavesOutOnlyTheFileThatDidNotAnswer(t *testing.T) {
	r, c := slow(), &clocks{}
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: hanging{r, func() { c.cancels[len(c.cancels)-1]() }}, WithTimeout: c.with})
	result, err := s.Discover(context.Background())
	// The second name of the slow file does not wait for it again.
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer", "/last offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt, local}) || r.asked != 3 {
		t.Fatal(result, err, r.asked)
	}
}

// late is a signature tool that did not answer about one file in time, while
// there was time left for the file.
type late struct{ *recorded }

func (l late) Inspect(ctx context.Context, path string) codex.Inspection {
	got := l.recorded.Inspect(ctx, path)
	if path == "/slow" {
		return codex.Inspection{Verified: true, Trusted: true, Unfinished: true}
	}
	return got
}

func TestDiscoverSaysNothingOfAFileWhoseSignatureWasNotFinished(t *testing.T) {
	r := slow()
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: late{r}, WithTimeout: context.WithTimeout})
	result, err := s.Discover(context.Background())
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer", "/last offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt, local}) || r.asked != 3 {
		t.Fatal(result, err, r.asked)
	}
}

// moving leads the first name elsewhere once the signature was asked.
type moving struct{ *recorded }

func (m moving) Resolve(name string) (string, codex.Refusal) {
	if name == brew && m.asked > 0 {
		return "/elsewhere", ""
	}
	return m.recorded.Resolve(name)
}

func TestDiscoverOffersAStableNameOfAFileWhoseOtherNameMoved(t *testing.T) {
	r := one(signed)
	r.s.Nodes[local] = r.s.Nodes[brew]
	s := New(Dependencies{Places: places("", "x86"), Files: moving{r}, Signatures: r, WithTimeout: context.WithTimeout})
	result, err := s.Discover(context.Background())
	if err != nil || result.Incomplete || len(result.Candidates) != 1 || result.Candidates[0].Requested != local ||
		result.Candidates[0].Verdict != codex.Offer {
		t.Fatal(result, err)
	}
}

func TestDiscoverRefusesMorePlacesThanAnAnswerMayName(t *testing.T) {
	listing := codex.Places{Listings: []codex.Listing{{Directory: "/d", Prefix: "v", Suffix: "codex"}}}
	// The listed directory is named too.
	for versions, refused := range map[int]bool{maximumPlaces - 1: false, maximumPlaces: true} {
		r := one(`{"listings":{"/d":[]}}`)
		for i := range versions {
			r.s.Listings["/d"] = append(r.s.Listings["/d"], fmt.Sprintf("v%d", i))
		}
		result, err := searcher(listing, r).Discover(context.Background())
		if errors.Is(err, ErrUnbounded) != refused || reflect.DeepEqual(result, codex.Discovery{}) != refused {
			t.Fatal(versions, result, err)
		}
		if !refused && len(result.Searched) != maximumPlaces {
			t.Fatal(len(result.Searched))
		}
	}
	if maximumPlaces != 32 {
		t.Fatal("the evidence schema accepts 32")
	}
}

func TestDiscoverJudgesOneFileOnceAndNamesEachPlace(t *testing.T) {
	r := one(signed)
	r.s.Nodes["/usr/local/bin/codex"] = r.s.Nodes[brew]
	result, err := searcher(places("", "x86"), r).Discover(context.Background())
	if err != nil || r.asked != 1 || r.read["/c"] != 2 || len(result.Candidates) != 1 ||
		result.Candidates[0].Requested != brew || result.Candidates[0].Verdict != codex.Offer {
		t.Fatal(result, err, r.asked, r.read)
	}
}

// spent ends the bound of the first look at one name once it has answered: as
// the link is resolved, or later, while the file is being read.
type spent struct {
	*recorded
	c     *clocks
	later bool
	look  context.CancelFunc
}

func (s *spent) Resolve(name string) (string, codex.Refusal) {
	canonical, refusal := s.recorded.Resolve(name)
	if name == app && s.look == nil {
		if s.look = s.c.cancels[len(s.c.cancels)-1]; !s.later {
			s.look()
		}
	}
	return canonical, refusal
}

func (s *spent) Identify(ctx context.Context, path string) codex.Identified {
	if s.later && path == "/slow" {
		s.look()
	}
	return s.recorded.Identify(ctx, path)
}

func TestDiscoverGivesALookAndItsFileATimeOfTheirOwn(t *testing.T) {
	for name, later := range map[string]bool{"as the link is resolved": false, "while the file is read": true} {
		t.Run(name, func(t *testing.T) {
			c := &clocks{}
			// Two names of "/slow", the first of them alone ahead of it.
			r := &spent{recorded: slow(), c: c, later: later}
			s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: r, WithTimeout: c.with})
			result, err := s.Discover(context.Background())
			if err != nil || result.Incomplete == later ||
				!slices.Equal(paths(result), []string{"/first offer", "/slow offer", "/last offer"}) {
				t.Fatal(paths(result), result.Searched, result.Incomplete, err)
			}
			for _, bound := range c.bounds[1:] {
				if bound != candidateBudget {
					t.Fatal(c.bounds)
				}
			}
		})
	}
}

func TestDiscoverReadsNoFileOnceItsOwnTimeHasEnded(t *testing.T) {
	r, c := slow(), &clocks{}
	// The search, three bounds of the first file, the look at the next name, and
	// then the whole time ends before that file is read.
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: r,
		WithTimeout: func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			if len(c.cancels) == 5 {
				c.cancels[0]()
			}
			return c.with(ctx, d)
		}})
	result, err := s.Discover(context.Background())
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || r.read["/slow"] != 0 || r.read["/last"] != 0 {
		t.Fatal(paths(result), result.Searched, result.Incomplete, r.read, err)
	}
}
