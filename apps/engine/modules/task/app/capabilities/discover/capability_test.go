package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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

func searcher(p codex.Places, r *recorded) *Capability {
	return New(Deps{Places: p, Files: r, Signatures: r, WithTimeout: context.WithTimeout})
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

const (
	bundled = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
	npm     = "/home/owner/.nvm/versions/node/v24/bin/codex"
)

var openAI = codex.Inspection{Verified: true, Trusted: true}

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

func (m *machine) Resolve(name string) (string, codex.Refusal) {
	if link := m.files[name].link; link != "" {
		return link, ""
	}
	return name, ""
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

func (m *machine) Pick(_ context.Context, name string, expected *codex.Expected) (codex.Probed, error) {
	if m.before != nil {
		m.before(name)
	}
	file := m.files[name]
	if expected == nil || *expected != (codex.Expected{Path: name, SHA256: file.identity.Digest}) {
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
	return &program{identity: codex.Identity{Inode: 1, Digest: digest}, signature: openAI,
		proof: codex.Probed{Version: "1.0.0", Handoff: stands, Followup: stands, Message: stands, Interrupt: stands, Unattended: stands}}
}

// agents searches the places in the given order.
func agents(m *machine, paths ...string) *Capability {
	var places codex.Places
	for _, path := range paths {
		places.Fixed = append(places.Fixed, codex.Place{Path: path, Source: codex.SourceHomebrew})
	}
	return New(Deps{Places: places, Files: m, Signatures: m, Probe: m, WithTimeout: context.WithTimeout})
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
