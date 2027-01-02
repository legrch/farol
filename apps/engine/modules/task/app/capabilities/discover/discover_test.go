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

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func view(result codex.Discovery) any {
	candidates := []map[string]any{}
	for _, c := range result.Candidates {
		row := map[string]any{
			"requestedPath": c.Requested,
			"path":          c.Path,
			"source":        string(c.Source),
			"origin":        string(c.Origin),
			"verdict":       string(c.Verdict),
		}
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
	raw, _ := json.Marshal(map[string]any{
		"candidates": candidates,
		"searched":   result.Searched,
	})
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
		result, err := searcher(places(fixture.Home, s.Arch), &recorded{
			s:    s,
			read: map[string]int{},
		}).Discover(context.Background())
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
type moved struct {
	*recorded
}

func (m moved) Resolve(name string) *clientport.ResolveResult {
	if m.asked > 0 {
		return &clientport.ResolveResult{
			Path:    "/elsewhere",
			Refusal: "",
		}
	}
	return m.recorded.Resolve(name)
}

func TestDiscoverRefusesANameThatMovedUnderTheSignature(t *testing.T) {
	r := one(signed)
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      moved{r},
		Signatures: r,
		Deadlines:  systemclock.System{},
	})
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
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      r,
		Signatures: hanging{r, func() { c.cancels[0]() }},
		Deadlines:  discoverTimeout(c.with),
	})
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
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      r,
		Signatures: hanging{r, func() { c.cancels[len(c.cancels)-1]() }},
		Deadlines:  discoverTimeout(c.with),
	})
	result, err := s.Discover(context.Background())
	// The second name of the slow file does not wait for it again.
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer", "/last offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt, local}) || r.asked != 3 {
		t.Fatal(result, err, r.asked)
	}
}

// late is a signature tool that did not answer about one file in time, while
// there was time left for the file.
type late struct {
	*recorded
}

func (l late) Inspect(ctx context.Context, path string) codex.Inspection {
	got := l.recorded.Inspect(ctx, path)
	if path == "/slow" {
		return codex.Inspection{
			Verified:   true,
			Trusted:    true,
			Unfinished: true,
		}
	}
	return got
}

func TestDiscoverSaysNothingOfAFileWhoseSignatureWasNotFinished(t *testing.T) {
	r := slow()
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      r,
		Signatures: late{r},
		Deadlines:  systemclock.System{},
	})
	result, err := s.Discover(context.Background())
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer", "/last offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt, local}) || r.asked != 3 {
		t.Fatal(result, err, r.asked)
	}
}

// moving leads the first name elsewhere once the signature was asked.
type moving struct {
	*recorded
}

func (m moving) Resolve(name string) *clientport.ResolveResult {
	if name == brew && m.asked > 0 {
		return &clientport.ResolveResult{
			Path:    "/elsewhere",
			Refusal: "",
		}
	}
	return m.recorded.Resolve(name)
}

func TestDiscoverOffersAStableNameOfAFileWhoseOtherNameMoved(t *testing.T) {
	r := one(signed)
	r.s.Nodes[local] = r.s.Nodes[brew]
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      moving{r},
		Signatures: r,
		Deadlines:  systemclock.System{},
	})
	result, err := s.Discover(context.Background())
	if err != nil || result.Incomplete || len(result.Candidates) != 1 || result.Candidates[0].Requested != local ||
		result.Candidates[0].Verdict != codex.Offer {
		t.Fatal(result, err)
	}
}

func TestDiscoverRefusesMorePlacesThanAnAnswerMayName(t *testing.T) {
	listing := codex.Places{Listings: []codex.Listing{{Directory: "/d", Prefix: "v", Suffix: "codex"}}}
	// The listed directory is named too.
	for versions, refused := range map[int]bool{
		maximumPlaces - 1: false,
		maximumPlaces:     true,
	} {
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

func (s *spent) Resolve(name string) *clientport.ResolveResult {
	resolved := s.recorded.Resolve(name)
	canonical, refusal := resolved.Path, resolved.Refusal
	if name == app && s.look == nil {
		if s.look = s.c.cancels[len(s.c.cancels)-1]; !s.later {
			s.look()
		}
	}
	return &clientport.ResolveResult{
		Path:    canonical,
		Refusal: refusal,
	}
}

func (s *spent) Identify(ctx context.Context, path string) codex.Identified {
	if s.later && path == "/slow" {
		s.look()
	}
	return s.recorded.Identify(ctx, path)
}

func TestDiscoverGivesALookAndItsFileATimeOfTheirOwn(t *testing.T) {
	for name, later := range map[string]bool{
		"as the link is resolved": false,
		"while the file is read":  true,
	} {
		t.Run(name, func(t *testing.T) {
			c := &clocks{}
			// Two names of "/slow", the first of them alone ahead of it.
			r := &spent{
				recorded: slow(),
				c:        c,
				later:    later,
			}
			s := New(Deps{
				Places:     places("", "x86"),
				Files:      r,
				Signatures: r,
				Deadlines:  discoverTimeout(c.with),
			})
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
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      r,
		Signatures: r,
		Deadlines: discoverTimeout(func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			if len(c.cancels) == 5 {
				c.cancels[0]()
			}
			return c.with(ctx, d)
		}),
	})
	result, err := s.Discover(context.Background())
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || r.read["/slow"] != 0 || r.read["/last"] != 0 {
		t.Fatal(paths(result), result.Searched, result.Incomplete, r.read, err)
	}
}

func searcher(p codex.Places, r *recorded) *Capability {
	return New(Deps{
		Places:     p,
		Files:      r,
		Signatures: r,
		Deadlines:  systemclock.System{},
	})
}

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

func (r *recorded) Resolve(name string) *clientport.ResolveResult {
	node := r.s.Nodes[name]
	switch {
	case node.Fails == "loop":
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.SymlinkLoop,
		}
	case node.Fails != "":
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.Unreadable,
		}
	case node.To != "":
		return &clientport.ResolveResult{
			Path:    node.To,
			Refusal: "",
		}
	}
	return &clientport.ResolveResult{
		Path:    name,
		Refusal: "",
	}
}

func (r *recorded) Versions(directory string) []string { return r.s.Listings[directory] }

func (r *recorded) Identify(_ context.Context, path string) codex.Identified {
	at := r.read[path]
	r.read[path] = at + 1
	next := r.s.Files[path][at]
	identified := codex.Identified{
		Refusal:  codex.Refusal(next.Reason),
		Measured: next.Bytes != nil,
	}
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
	return codex.Inspection{
		Verified: answer.Verified,
		Trusted:  answer.Trusted,
		Team:     answer.Team,
	}
}

// places are those the recorder's desktop searched for this architecture.
func places(home, arch string) codex.Places {
	p := codex.Places{Fixed: []codex.Place{
		{Path: "/Applications/ChatGPT.app/Contents/Resources/codex", Source: codex.SourceChatGPTApp},
		{Path: "/Applications/Codex.app/Contents/Resources/codex", Source: codex.SourceCodexApp},
		{Path: brew, Source: codex.SourceHomebrew},
		{Path: "/usr/local/bin/codex", Source: codex.SourceHomebrew},
	}}
	platform, ok := map[string][2]string{
		"":      {"arm64", "aarch64"},
		"arm64": {"arm64", "aarch64"},
		"x64":   {"x64", "x86_64"},
	}[arch]
	if ok {
		p.Listings = []codex.Listing{{
			Directory: home + "/.nvm/versions/node",
			Prefix:    "v",
			Source:    codex.SourceNPM,
			Suffix:    fmt.Sprintf("lib/node_modules/@openai/codex/node_modules/@openai/codex-darwin-%s/vendor/%s-apple-darwin/bin/codex", platform[0], platform[1]),
		}}
	}
	return p
}

const brew = "/opt/homebrew/bin/codex"

func one(body string) *recorded {
	var s scenario
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		panic(err)
	}
	return &recorded{
		s:    s,
		read: map[string]int{},
	}
}

const signed = `{"nodes":{"/opt/homebrew/bin/codex":{"kind":"link","to":"/c"}},` +
	`"files":{"/c":[{"ok":true,"bytes":1,"sha256":"a"},{"ok":true,"bytes":1,"sha256":"a"}]},` +
	`"signatures":{"/c":{"verified":true,"trustedOpenAI":true}}}`

// clocks hands out the bounds the capability asks for and lets a test end one.
type clocks struct {
	bounds  []time.Duration
	cancels []context.CancelFunc
}

func (c *clocks) with(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	c.bounds, c.cancels = append(c.bounds, d), append(c.cancels, cancel)
	return ctx, cancel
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

func paths(result codex.Discovery) []string {
	found := []string{}
	for _, c := range result.Candidates {
		found = append(found, c.Path+" "+string(c.Verdict))
	}
	return found
}

const npm = "/home/owner/.nvm/versions/node/v24/bin/codex"

var openAI = codex.Inspection{
	Verified: true,
	Trusted:  true,
}

// program is one disposable stand-in executable: its bytes, its file, its
// signature and what its schema would prove.
type program struct {
	link      string
	identity  codex.Identity
	signature codex.Inspection
	proof     codex.Probed
	refusal   *domain.CodexFailure
}

// machine stands for the files, the signatures and the probe.
type machine struct {
	files map[string]*program
	// ran are the executables that were run, in order.
	ran []string
	// before happens between the judging of a file and its run.
	before func(path string)
}

func (m *machine) Entry(name string) codex.Entry {
	if m.files[name] == nil {
		return codex.Absent
	}
	return codex.Named
}

func (m *machine) Resolve(name string) *clientport.ResolveResult {
	if link := m.files[name].link; link != "" {
		return &clientport.ResolveResult{
			Path:    link,
			Refusal: "",
		}
	}
	return &clientport.ResolveResult{
		Path:    name,
		Refusal: "",
	}
}

func (m *machine) Versions(string) []string { return nil }

func (m *machine) Identify(_ context.Context, path string) codex.Identified {
	file := m.files[path]
	if file == nil || file.link != "" {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	return codex.Identified{Identity: file.identity}
}

func (m *machine) Inspect(_ context.Context, path string) codex.Inspection {
	return m.files[path].signature
}

func (m *machine) Pick(_ context.Context, input clientport.PickParams) (codex.Probed, error) {
	name, expected := input.Name, input.Expected

	if m.before != nil {
		m.before(name)
	}
	file := m.files[name]
	if expected == nil || *expected != (codex.Expected{
		Path:   name,
		SHA256: file.identity.Digest,
	}) {
		return codex.Probed{}, &domain.CodexFailure{Code: codex.CandidateStale}
	}
	m.ran = append(m.ran, name)
	if file.refusal != nil {
		return codex.Probed{}, file.refusal
	}
	proof := file.proof
	proof.Path, proof.SHA256 = name, file.identity.Digest
	return proof, nil
}

func proven(digest string) *program {
	stands := codex.Witness{SchemaSHA256: "s"}
	return &program{
		identity: codex.Identity{
			Inode:  1,
			Digest: digest,
		},
		signature: openAI,
		proof: codex.Probed{
			Version:    "1.0.0",
			Handoff:    stands,
			Followup:   stands,
			Message:    stands,
			Interrupt:  stands,
			Unattended: stands,
		},
	}
}

// agents searches the places in the given order.
func agents(m *machine, paths ...string) *Capability {
	var places codex.Places
	for _, path := range paths {
		places.Fixed = append(places.Fixed, codex.Place{
			Path:   path,
			Source: codex.SourceHomebrew,
		})
	}
	return New(Deps{
		Places:     places,
		Files:      m,
		Signatures: m,
		Probe:      m,
		Deadlines:  systemclock.System{},
	})
}

// resolved is the path that was answered, or the code of why there is none.
func resolved(t *testing.T, s *Capability, saved codex.Expected) string {
	t.Helper()
	probed, err := s.Select(context.Background(), saved)
	if err == nil {
		return probed.Path
	}
	var failed *domain.CodexFailure
	if !errors.As(err, &failed) {
		t.Fatal(err)
	}
	return failed.Code
}

type discoverTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f discoverTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (discoverTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
