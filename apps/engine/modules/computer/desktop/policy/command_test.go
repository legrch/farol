package policy

import (
	"context"
	"errors"
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// seen keeps the command a change reached the owner as.
type seen struct {
	change *service.ChangeCommand
}

func (s *seen) Change(_ context.Context, c service.ChangeCommand) (*service.ChangeResult, error) {
	s.change = &c
	return &service.ChangeResult{Outcome: service.Outcome{Status: service.Done}}, nil
}

func TestCommandRefusesBeforeTheOwner(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, row := range []struct{ kind, input string }{
		{"", `{}`},
		{"forget", `{}`},
		{"resume", `{}`},
		{"rename", `{"name":"  "}`},
		{"rename", `{"name":"` + strings.Repeat("n", 81) + `"}`},
		{"rename", `{"name":"a","also":1}`},
		{"rename", `{`},
		{"rename", `["a"]`},
		{"add", `{"id":"i","home":"/h","root":"/r","label":"","access":"read"}`},
		{"exclude", `{"workspaceId":"w","excludedPaths":[1]}`},
		{"commands", `{"commands":"all"}`},
		{"policy", `{"filePolicy":"other"}`},
		{"check", `{"workspaceId":"w","expectedGeneration":1,"buildId":"short","rootIdentity":{"device":"1","inode":"2"},"success":true,"at":""}`},
		{"selectTunnel", `{"tunnelId":"with space"}`},
		{"completeCredential", `{"tunnelId":"t","generation":1.5}`},
		{"releaseCredential", `{"generation":1}`},
		{"recordCredential", `{"credential":"present"}`},
		{"observeRuntime", `{"state":"ready","runtimeGeneration":"x","computerGeneration":1,"buildId":"` + digest + `"}`},
		{"general", `{"openAtLaunch":"home","sidebarDefault":"full"}`},
		{"visitStep", `{"step":"other"}`},
		{"journey", `{"currentStep":"chatgpt","dismissed":true}`},
		// The desktop's own word that setup is complete is no input.
		{"journey", `{"currentStep":"chatgpt","dismissed":true,"complete":true}`},
		{"journey", `{"currentStep":"chatgpt","dismissed":true,"signIn":null,"complete":true}`},
		{"journey", `{"currentStep":"chatgpt","dismissed":true,"signIn":{"state":"authenticated"}}`},
		{"journey", `{"currentStep":"chatgpt","dismissed":true,"signIn":{"state":"signed in","binding":null,"check":null}}`},
		{"observeChatGpt", `{"observation":{"state":"signed_out","profile":"p"},"preserve":false}`},
		{"codexHostFailure", `{"failure":"failed"}`},
		{"clearCodexHost", `{"also":1}`},
		{"keep", `{"also":1}`},
		{"codexRoute", `{}`},
	} {
		if run, err := Command(Asked{Kind: row.kind, Input: []byte(row.input)}); err == nil || run != nil {
			t.Errorf("%s %s was read", row.kind, row.input)
		}
	}
}

// The raw text of an input enters here alone. A member that it repeats is one
// member, with its last value, as the desktop's own reader has it, and anything
// after the input makes it none: the rules behind it are given what a document
// spells.
func TestTheRawInputIsReadOnce(t *testing.T) {
	change, err := Decided(Asked{Kind: "rename", Input: []byte(`{"name":"First","name":"Last"} `)})
	if err != nil {
		t.Fatal(err)
	}
	next, err := change(kept(t, ""))
	if err != nil || next.Text("computer.name") != "Last" {
		t.Fatal(next.Text("computer.name"), err)
	}
	for _, input := range []string{`{"name":"First"}x`, `{"name":"First"} {}`, `{"name":"First"},`, `{"name":"a\ud83d"}`} {
		if run, err := Command(Asked{Kind: "rename", Input: []byte(input)}); err == nil || run != nil {
			t.Error(input, "was read")
		}
	}
}

// Every kind that a rule decides has its rule, and no edit of the write has one.
func TestEveryRuledKindHasItsRule(t *testing.T) {
	for kind := range ruled {
		if !policy.Known(kind) {
			t.Error("no rule for", kind)
		}
	}
	for kind := range edits {
		if policy.Known(kind) {
			t.Error("two ways to make", kind)
		}
	}
}

// provenCodex is a document whose saved Codex has a proven handoff.
func provenCodex(t *testing.T) *document.Object {
	t.Helper()
	held, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	codex, err := document.Decode([]byte(`{"executablePath":"/x/codex","localVerification":{},"taskSource":{"evidence":{"handoff":{"status":"supported"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return held.With("nativeHosts.codex", codex)
}

func TestCommandAsksOfTheWrite(t *testing.T) {
	revision := uint64(4)
	digest := strings.Repeat("a", 64)
	signedIn := `{"state":"authenticated","binding":{"documentGeneration":1,"sequence":2},"check":{"buildId":"` + digest +
		`","binding":{"documentGeneration":1,"sequence":1}}}`
	for _, row := range []struct {
		kind, input string
		asked       func(*service.ChangeCommand) bool
	}{
		{"rename", `{"name":" Mac "}`, func(c *service.ChangeCommand) bool { return c.Rule != nil && c.Edit == nil && !c.SkipUnchanged }},
		{"access", `{"workspaceId":"w","access":"read"}`, func(c *service.ChangeCommand) bool { return c.SkipUnchanged }},
		{"capture", `{}`, func(c *service.ChangeCommand) bool { return c.SkipUnchanged }},
		{"beginCredential", `{}`, func(c *service.ChangeCommand) bool { return c.Holds != nil }},
		{"releaseCredential", `{"generation":1,"revision":2}`, func(c *service.ChangeCommand) bool { return c.Settle }},
		{"clearPending", `{}`, func(c *service.ChangeCommand) bool { return c.Proven && c.Require == nil }},
		{"attach", `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
			func(c *service.ChangeCommand) bool { return c.Proven && c.Require != nil }},
		// A signed-in page alone proves nothing over a document with nothing set up.
		{"journey", `{"currentStep":"verify","dismissed":true,"signIn":` + signedIn + `}`,
			func(c *service.ChangeCommand) bool { return c.Edit != nil && c.Finishing && !c.Proof(document.New()) }},
		{"journey", `{"currentStep":"verify","dismissed":false,"signIn":null}`,
			func(c *service.ChangeCommand) bool { return !c.Finishing && !c.Proof(document.New()) }},
		{"clearCodexRoute", `{}`, func(c *service.ChangeCommand) bool { return c.Edit != nil && c.Supersedes }},
		{"keep", `{}`, func(c *service.ChangeCommand) bool {
			held, err := document.Default("00000000-0000-4000-8000-000000000001")
			if err != nil {
				return false
			}
			next, err := c.Rule(held)
			return c.SkipUnchanged && next == held && err == nil
		}},
		// The paths of a check reach the rule that weighs them.
		{"codexHost", `{"executablePath":"/y/codex","selectedPath":"/y/codex","executableSha256":"` + digest +
			`","version":"1.2.4","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
			func(c *service.ChangeCommand) bool {
				_, err := c.Rule(provenCodex(t))
				return c.Host && c.Edit == nil && errors.Is(err, settings.HostIncompatible) &&
					errors.Is(c.Saved(provenCodex(t)), settings.HostIncompatible)
			}},
		{"codexHost", `{"executablePath":"/y/codex","selectedPath":"/y/codex","missingPath":"/x/codex","executableSha256":"` + digest +
			`","version":"1.2.4","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
			func(c *service.ChangeCommand) bool {
				next, err := c.Rule(provenCodex(t))
				return err == nil && next.Text("nativeHosts.codex.executablePath") == "/y/codex" && c.Saved(provenCodex(t)) == nil
			}},
		{"codexHostFailure", `{"failure":"unreachable","selectedPath":"/y/codex","canonicalPath":"/y/codex"}`,
			func(c *service.ChangeCommand) bool {
				held := provenCodex(t)
				next, err := c.Rule(held)
				return c.Host && c.SkipUnchanged && err == nil && next == held
			}},
		{"codexHostFailure", `{"failure":"unreachable","selectedPath":"/y/link","canonicalPath":"/x/codex"}`,
			func(c *service.ChangeCommand) bool {
				held := provenCodex(t)
				next, err := c.Rule(held)
				return err == nil && next != held
			}},
		{"clearCodexHost", `{}`, func(c *service.ChangeCommand) bool { return c.Host }},
	} {
		run, err := Command(Asked{Kind: row.kind, Revision: &revision, Input: []byte(row.input)})
		if err != nil {
			t.Fatalf("%s: %v", row.kind, err)
		}
		owner := &seen{}
		if outcome, err := run(t.Context(), owner); err != nil || outcome.Status != service.Done {
			t.Fatalf("%s: %v %v", row.kind, outcome, err)
		}
		if owner.change == nil || owner.change.Revision == nil || *owner.change.Revision != revision || !row.asked(owner.change) {
			t.Errorf("%s asked %+v", row.kind, owner.change)
		}
	}
}
