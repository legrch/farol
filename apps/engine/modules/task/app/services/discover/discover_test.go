package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type reading struct {
	OK     bool   `json:"ok"`
	Bytes  *int64 `json:"bytes"`
	Digest string `json:"sha256"`
	Reason string `json:"reason"`
}

type scenario struct {
	Name  string `json:"name"`
	Arch  string `json:"arch"`
	Nodes map[string]struct {
		Kind  string `json:"kind"`
		To    string `json:"to"`
		Fails string `json:"fails"`
	} `json:"nodes"`
	Listings   map[string][]string        `json:"listings"`
	Files      map[string][]reading       `json:"files"`
	Signatures map[string]json.RawMessage `json:"signatures"`
	Expect     any                        `json:"expect"`
}

// recorded answers as the fakes of the desktop's recorder did.
type recorded struct {
	s     scenario
	read  map[string]int
	asked int
}

func (r *recorded) Entry(name string) codex.Entry {
	node, ok := r.s.Nodes[name]
	switch {
	case !ok:
		return codex.Absent
	case node.Kind == "directory":
		return codex.Other
	}
	return codex.Named
}

func (r *recorded) Resolve(name string) (string, codex.Refusal) {
	node := r.s.Nodes[name]
	switch {
	case node.Fails == "loop":
		return "", codex.SymlinkLoop
	case node.Fails != "":
		return "", codex.Unreadable
	case node.To != "":
		return node.To, ""
	}
	return name, ""
}

func (r *recorded) Versions(directory string) []string { return r.s.Listings[directory] }

func (r *recorded) Identify(_ context.Context, path string) codex.Identified {
	at := r.read[path]
	r.read[path] = at + 1
	next := r.s.Files[path][at]
	identified := codex.Identified{Refusal: codex.Refusal(next.Reason), Measured: next.Bytes != nil}
	if next.Bytes != nil {
		identified.Identity.Size = *next.Bytes
	}
	if next.OK {
		identified.Identity.Digest = next.Digest
	}
	return identified
}

func (r *recorded) Inspect(_ context.Context, path string) codex.Inspection {
	r.asked++
	var answer struct {
		Verified bool   `json:"verified"`
		Trusted  bool   `json:"trustedOpenAI"`
		Team     string `json:"teamIdentifier"`
	}
	// An absent or failed inspection proves nothing.
	if json.Unmarshal(r.s.Signatures[path], &answer) != nil {
		return codex.Inspection{}
	}
	return codex.Inspection{Verified: answer.Verified, Trusted: answer.Trusted, Team: answer.Team}
}

// places are those the recorder's desktop searched for this architecture.
func places(home, arch string) codex.Places {
	p := codex.Places{Fixed: []codex.Place{
		{Path: "/Applications/ChatGPT.app/Contents/Resources/codex", Source: codex.SourceChatGPTApp},
		{Path: "/Applications/Codex.app/Contents/Resources/codex", Source: codex.SourceCodexApp},
		{Path: brew, Source: codex.SourceHomebrew},
		{Path: "/usr/local/bin/codex", Source: codex.SourceHomebrew},
	}}
	platform, ok := map[string][2]string{"": {"arm64", "aarch64"}, "arm64": {"arm64", "aarch64"}, "x64": {"x64", "x86_64"}}[arch]
	if ok {
		p.Listings = []codex.Listing{{Directory: home + "/.nvm/versions/node", Prefix: "v", Source: codex.SourceNPM,
			Suffix: fmt.Sprintf("lib/node_modules/@openai/codex/node_modules/@openai/codex-darwin-%s/vendor/%s-apple-darwin/bin/codex", platform[0], platform[1])}}
	}
	return p
}

func view(result *DiscoverResult) any {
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

func service(p codex.Places, r *recorded) *Service {
	return New(Dependencies{Places: p, Files: r, Signatures: r, WithTimeout: context.WithTimeout})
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
		result, err := service(places(fixture.Home, s.Arch), &recorded{s: s, read: map[string]int{}}).Discover(context.Background(), DiscoverQuery{})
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

const brew = "/opt/homebrew/bin/codex"

func one(body string) *recorded {
	var s scenario
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		panic(err)
	}
	return &recorded{s: s, read: map[string]int{}}
}

const signed = `{"nodes":{"/opt/homebrew/bin/codex":{"kind":"link","to":"/c"}},` +
	`"files":{"/c":[{"ok":true,"bytes":1,"sha256":"a"},{"ok":true,"bytes":1,"sha256":"a"}]},` +
	`"signatures":{"/c":{"verified":true,"trustedOpenAI":true}}}`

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
	result, err := s.Discover(context.Background(), DiscoverQuery{})
	if err != nil || len(result.Candidates) != 1 || result.Candidates[0].Refusal != codex.Changed || result.Candidates[0].Verdict != codex.Refused {
		t.Fatal(result, err)
	}
}

// clocks hands out the bounds the service asks for and lets a test end one.
type clocks struct {
	bounds  []time.Duration
	cancels []context.CancelFunc
}

func (c *clocks) with(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	c.bounds, c.cancels = append(c.bounds, d), append(c.cancels, cancel)
	return ctx, cancel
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

const (
	chatgpt = "/Applications/ChatGPT.app/Contents/Resources/codex"
	app     = "/Applications/Codex.app/Contents/Resources/codex"
	local   = "/usr/local/bin/codex"
)

// Two names of one file that does not answer, between two good files.
func slow() *recorded {
	good := `{"ok":true,"bytes":1,"sha256":"%s"},{"ok":true,"bytes":1,"sha256":"%s"}`
	signature := `{"verified":true,"trustedOpenAI":true}`
	return one(`{"nodes":{` +
		`"` + chatgpt + `":{"kind":"link","to":"/first"},"` + app + `":{"kind":"link","to":"/slow"},` +
		`"` + brew + `":{"kind":"link","to":"/slow"},"` + local + `":{"kind":"link","to":"/last"}},` +
		`"files":{"/first":[` + fmt.Sprintf(good, "a", "a") + `],"/slow":[` + fmt.Sprintf(good, "b", "b") + `],"/last":[` + fmt.Sprintf(good, "c", "c") + `]},` +
		`"signatures":{"/first":` + signature + `,"/slow":` + signature + `,"/last":` + signature + `}}`)
}

func paths(result *DiscoverResult) []string {
	found := []string{}
	for _, c := range result.Candidates {
		found = append(found, c.Path+" "+string(c.Verdict))
	}
	return found
}

func TestDiscoverKeepsWhatItFinishedWhenTheTimeEnds(t *testing.T) {
	r, c := slow(), &clocks{}
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: hanging{r, func() { c.cancels[0]() }}, WithTimeout: c.with})
	result, err := s.Discover(context.Background(), DiscoverQuery{})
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
	result, err := s.Discover(context.Background(), DiscoverQuery{})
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
	result, err := s.Discover(context.Background(), DiscoverQuery{})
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
	result, err := s.Discover(context.Background(), DiscoverQuery{})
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
		result, err := service(listing, r).Discover(context.Background(), DiscoverQuery{})
		if errors.Is(err, ErrUnbounded) != refused || (result == nil) != refused {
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
	result, err := service(places("", "x86"), r).Discover(context.Background(), DiscoverQuery{})
	if err != nil || r.asked != 1 || r.read["/c"] != 2 || len(result.Candidates) != 1 ||
		result.Candidates[0].Requested != brew || result.Candidates[0].Verdict != codex.Offer {
		t.Fatal(result, err, r.asked, r.read)
	}
}

// stuck holds one step of one path as a call on a dead file system does: it
// returns only once released. An empty path holds that step of every path.
type stuck struct {
	*recorded
	step, path string
	// skip lets that many calls of the step through first.
	skip    int32
	calls   atomic.Int32
	end     func()
	release chan struct{}
}

func hung(t *testing.T, r *recorded, step, path string, end func()) *stuck {
	h := &stuck{recorded: r, step: step, path: path, end: end, release: make(chan struct{})}
	t.Cleanup(h.free)
	return h
}

func (h *stuck) free() {
	select {
	case <-h.release:
	default:
		close(h.release)
	}
}

// held reports a call that was held: it says nothing of the file.
func (h *stuck) held(step, path string) bool {
	select {
	case <-h.release:
		return false
	default:
	}
	if step != h.step || h.path != "" && path != h.path || h.calls.Add(1) <= h.skip {
		return false
	}
	h.end()
	<-h.release
	return true
}

func (h *stuck) Entry(name string) codex.Entry {
	if h.held("entry", name) {
		return codex.Absent
	}
	return h.recorded.Entry(name)
}

func (h *stuck) Resolve(name string) (string, codex.Refusal) {
	if h.held("resolve", name) {
		return "", codex.Unreadable
	}
	return h.recorded.Resolve(name)
}

func (h *stuck) Versions(directory string) []string {
	if h.held("versions", directory) {
		return nil
	}
	return h.recorded.Versions(directory)
}

func (h *stuck) Identify(ctx context.Context, path string) codex.Identified {
	if h.held("identify", path) {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	return h.recorded.Identify(ctx, path)
}

func (h *stuck) Inspect(ctx context.Context, path string) codex.Inspection {
	if h.held("inspect", path) {
		return codex.Inspection{}
	}
	return h.recorded.Inspect(ctx, path)
}

func searching(p codex.Places, h *stuck, c *clocks) *Service {
	return New(Dependencies{Places: p, Files: h, Signatures: h, WithTimeout: c.with})
}

// answered is one search, which must answer while its read still hangs.
func answered(t *testing.T, ctx context.Context, s *Service, h *stuck) *DiscoverResult {
	t.Helper()
	// The recorded readings start over with each search.
	h.read = map[string]int{}
	over := make(chan *DiscoverResult, 1)
	go func() {
		result, err := s.Discover(ctx, DiscoverQuery{})
		if err != nil {
			t.Error(err)
		}
		over <- result
	}()
	select {
	case result := <-over:
		if result == nil {
			t.FailNow()
		}
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("the search waits for a read that hangs")
		return nil
	}
}

// whole is a search once the released read has returned.
func whole(t *testing.T, s *Service, h *stuck) *DiscoverResult {
	t.Helper()
	h.free()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || time.Now().After(deadline) {
			return result
		}
	}
}

func last(c *clocks) func() { return func() { c.cancels[len(c.cancels)-1]() } }

func TestDiscoverAnswersBesideAReadThatHangs(t *testing.T) {
	all := []string{"/first offer", "/slow offer", "/last offer"}
	others := []string{"/first offer", "/last offer"}
	// The file is still judged under its other name.
	oneName := []string{chatgpt, brew, local}
	noName := []string{chatgpt, local}
	for name, held := range map[string]struct {
		step, path      string
		skip            int32
		found, searched []string
	}{
		"the name":                      {"entry", app, 0, all, oneName},
		"the link":                      {"resolve", app, 0, all, oneName},
		"the link after the signature":  {"resolve", app, 1, all, oneName},
		"the bytes":                     {"identify", "/slow", 0, others, noName},
		"the signature":                 {"inspect", "/slow", 0, others, noName},
		"the bytes after the signature": {"identify", "/slow", 1, others, noName},
	} {
		t.Run(name, func(t *testing.T) {
			c := &clocks{}
			h := hung(t, slow(), held.step, held.path, last(c))
			h.skip = held.skip
			s := searching(places("", "x86"), h, c)
			// The second search begins no read of what still hangs.
			for range 2 {
				result := answered(t, context.Background(), s, h)
				if !result.Incomplete || !slices.Equal(paths(result), held.found) || !slices.Equal(result.Searched, held.searched) {
					t.Fatal(paths(result), result.Searched, result.Incomplete)
				}
				if calls := h.calls.Load(); calls != held.skip+1 {
					t.Fatal("read again while it hangs:", calls)
				}
			}
			result := whole(t, s, h)
			if result.Incomplete || !slices.Equal(paths(result), all) || len(result.Searched) != 4 {
				t.Fatal(paths(result), result.Searched, result.Incomplete)
			}
		})
	}
}

func TestDiscoverNamesNoProgramWhereEveryReadHangs(t *testing.T) {
	c := &clocks{}
	h := hung(t, slow(), "entry", "", last(c))
	s := searching(places("", "x86"), h, c)
	for range 2 {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || len(result.Candidates) != 0 || len(result.Searched) != 0 || h.calls.Load() != 4 {
			t.Fatal(result, h.calls.Load())
		}
	}
}

func TestDiscoverAnswersBesideAListingThatHangs(t *testing.T) {
	c := &clocks{}
	h := hung(t, one(signed), "versions", "/d", last(c))
	s := searching(codex.Places{
		Fixed:    []codex.Place{{Path: brew, Source: codex.SourceHomebrew}},
		Listings: []codex.Listing{{Directory: "/d", Prefix: "v", Suffix: "codex"}},
	}, h, c)
	for range 2 {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || !slices.Equal(paths(result), []string{"/c offer"}) ||
			!slices.Equal(result.Searched, []string{brew}) || h.calls.Load() != 1 {
			t.Fatal(result, h.calls.Load())
		}
	}
	result := whole(t, s, h)
	if result.Incomplete || !slices.Equal(result.Searched, []string{"/d", brew}) {
		t.Fatal(result)
	}
}

func TestDiscoverEndsWithItsCallerWhileAReadHangs(t *testing.T) {
	ctx, closing := context.WithCancel(context.Background())
	h := hung(t, slow(), "inspect", "/slow", closing)
	s := New(Dependencies{Places: places("", "x86"), Files: h, Signatures: h, WithTimeout: context.WithTimeout})
	result := answered(t, ctx, s, h)
	// Nothing more is read for a caller that has gone.
	if !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || h.read["/last"] != 0 {
		t.Fatal(result, h.read)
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
			result, err := s.Discover(context.Background(), DiscoverQuery{})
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
	result, err := s.Discover(context.Background(), DiscoverQuery{})
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || r.read["/slow"] != 0 || r.read["/last"] != 0 {
		t.Fatal(paths(result), result.Searched, result.Incomplete, r.read, err)
	}
}

type panicking struct{ *recorded }

func (panicking) Resolve(string) (string, codex.Refusal) { panic("resolve") }

func TestDiscoverKeepsThePanicOfAReadItWaitsFor(t *testing.T) {
	r := one(signed)
	s := New(Dependencies{Places: places("", "x86"), Files: panicking{r}, Signatures: r, WithTimeout: context.WithTimeout})
	defer func() {
		if recover() != "resolve" {
			t.Fatal("the panic did not reach the search")
		}
	}()
	_, _ = s.Discover(context.Background(), DiscoverQuery{})
}
