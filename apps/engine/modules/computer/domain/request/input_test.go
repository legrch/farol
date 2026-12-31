package request

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/tests/support/kinds"
)

// first is a document with nothing set up.
func first(t *testing.T) *document.Object {
	t.Helper()
	d, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAnInputThatIsNoChangeIsNotRead(t *testing.T) {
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
		// The settings' owner checks a Codex itself.
		{"codexHost", `{}`},
		{"codexHostFailure", `{"failure":"unreachable"}`},
		{"clearCodexHost", `{"also":1}`},
		{"keep", `{"also":1}`},
		{"codexRoute", `{}`},
		// Another text would be saved in the place of half of a pair.
		{"rename", `{"name":"a\ud83d"}`},
	} {
		if command, err := (Asked{Kind: row.kind, Input: []byte(row.input)}).Command(""); err != ErrInput || command.Rule != nil || command.Edit != nil {
			t.Errorf("%s %s was read", row.kind, row.input)
		}
	}
}

// A pair is one character, and an escape that a name only spells is none.
func TestANameWithAPairIsReadAsItIs(t *testing.T) {
	for _, name := range []string{`\ud83d\ude00`, `\\ud83d`} {
		if _, err := (Asked{Kind: "rename", Input: []byte(`{"name":"` + name + `"}`)}).Command(""); err != nil {
			t.Error(name, err)
		}
	}
}

// The raw text of an input enters here alone. A member that it repeats is one
// member, with its last value, as the desktop's own reader has it, and anything
// after the input makes it none: the rules behind it are given what a document
// spells.
func TestTheRawInputIsReadOnce(t *testing.T) {
	change, err := (Asked{Kind: "rename", Input: []byte(`{"name":"First","name":"Last"} `)}).Decided()
	if err != nil {
		t.Fatal(err)
	}
	next, err := change(first(t))
	if err != nil || next.Text("computer.name") != "Last" {
		t.Fatal(next.Text("computer.name"), err)
	}
	for _, input := range []string{`{"name":"First"}x`, `{"name":"First"} {}`, `{"name":"First"},`, `{"name":"a\ud83d"}`} {
		if _, err := (Asked{Kind: "rename", Input: []byte(input)}).Decided(); err == nil {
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

func TestTheListedKindsAreEveryKind(t *testing.T) {
	made := slices.Concat(slices.Collect(maps.Keys(ruled)), slices.Collect(maps.Keys(edits)))
	slices.Sort(made)
	listed := slices.Sorted(slices.Values(kinds.Settings))
	if !slices.Equal(listed, slices.Compact(made)) {
		t.Errorf("listed %v, made %v", listed, made)
	}
}

func TestCommandAsksOfTheWrite(t *testing.T) {
	revision := uint64(4)
	digest := strings.Repeat("a", 64)
	signedIn := `{"state":"authenticated","binding":{"documentGeneration":1,"sequence":2},"check":{"buildId":"` + digest +
		`","binding":{"documentGeneration":1,"sequence":1}}}`
	for _, row := range []struct {
		kind, input string
		asked       func(*Change) bool
	}{
		{"rename", `{"name":" Mac "}`, func(c *Change) bool { return c.Rule != nil && c.Edit == nil && !c.SkipUnchanged }},
		{"access", `{"workspaceId":"w","access":"read"}`, func(c *Change) bool { return c.SkipUnchanged }},
		{"beginCredential", `{}`, func(c *Change) bool { return c.Holds != nil }},
		{"releaseCredential", `{"generation":1,"revision":2}`, func(c *Change) bool { return c.Settle }},
		// A signed-in page alone proves nothing over a document with nothing set up.
		{"journey", `{"currentStep":"verify","dismissed":true,"signIn":` + signedIn + `}`,
			func(c *Change) bool { return c.Edit != nil && c.Finishing && !c.Proof(document.New()) }},
		{"journey", `{"currentStep":"verify","dismissed":false,"signIn":null}`,
			func(c *Change) bool { return !c.Finishing && !c.Proof(document.New()) }},
		{"clearCodexRoute", `{}`, func(c *Change) bool { return c.Edit != nil && c.Supersedes }},
		{"keep", `{}`, func(c *Change) bool {
			held, err := document.Default("00000000-0000-4000-8000-000000000001")
			if err != nil {
				return false
			}
			next, err := c.Rule(held)
			return c.SkipUnchanged && next == held && err == nil
		}},
		{"clearCodexHost", `{}`, func(c *Change) bool { return c.Host }},
	} {
		command, err := (Asked{Kind: row.kind, Revision: &revision, Input: []byte(row.input)}).Command("")
		if err != nil {
			t.Fatalf("%s: %v", row.kind, err)
		}
		if command.Revision == nil || *command.Revision != revision || !row.asked(&command) {
			t.Errorf("%s asked %+v", row.kind, command)
		}
	}
}

// The desktop records six kinds by itself. An unknown kind and a change of the
// authority are none of them.
func TestOnlySixKindsAreRecordable(t *testing.T) {
	permitted := map[string]bool{
		"general": true, "visitStep": true, "journey": true, "observeChatGpt": true,
		"selectClient": true, "selectApp": true,
	}
	for kind := range permitted {
		if !(Asked{Kind: kind}).Recordable() {
			t.Error(kind, "is not recordable")
		}
	}
	for _, kind := range slices.Concat(kinds.Settings, []string{"", "forget", "access"}) {
		if (Asked{Kind: kind}).Recordable() != permitted[kind] {
			t.Errorf("%q: recordable %v", kind, !permitted[kind])
		}
	}
}

// signedInFinish is a Finish beside the sign-in the desktop saw and the build it
// was checked under.
func signedInFinish(state, build string) string {
	const reading = `{"documentGeneration":1,"sequence":1}`
	return `{"currentStep":"connect","dismissed":true,"signIn":{"state":"` + state + `","binding":` + reading +
		`,"check":{"buildId":"` + build + `","binding":` + reading + `}}}`
}

// setUp is what a document says of a setup that build has completed.
func setUp(t *testing.T, build string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(strings.NewReplacer("#B", build, "#F", "folder").Replace(`{
		"computer":{"generation":1,"workspaces":[{"workspaceId":"#F","rootIdentity":{"device":"1","inode":"2"},
			"accessCheck":{"buildId":"#B","computerGeneration":1,"rootIdentity":{"device":"1","inode":"2"}}}],"pendingEdit":null},
		"connectors":{"secureMcp":{"generation":1,"tunnelId":"t","tunnelClient":{},"credential":"stored",
			"chatgptApp":{"name":"Farol","tunnelId":"t","connectorGeneration":1},
			"runtime":{"state":"ready","connectorGeneration":1,"computerGeneration":1,"runtimeGeneration":"r","buildId":"#B"},
			"confirmed":{"tunnelId":"t","connectorGeneration":1,"confirmedAt":"2026-12-23T10:00:00.000Z"}}},
		"setup":{"chatgpt":{"reachable":"reachable","verified":{"buildId":"#B"}},
			"computer":{"reachable":"reachable","verified":{"buildId":"#B","configRevision":1,"workspaceId":"#F"}},
			"connect":{}}}`)))
	if err != nil {
		t.Fatal(err)
	}
	complete, _ := value.(*document.Object)
	return complete
}

// A first Finish is judged over the document and the running build. The desktop
// states only the sign-in, and a claim beside it is no input.
func TestAFirstFinishIsJudgedHere(t *testing.T) {
	build := strings.Repeat("a", 64)
	ask := func(input string) (Change, error) {
		return (Asked{Kind: "journey", Input: []byte(input)}).Command(build)
	}
	complete, seen := setUp(t, build), signedInFinish
	command, err := ask(seen("authenticated", build))
	if err != nil || !command.Finishing || !command.Proof(complete) {
		t.Fatal("a complete setup", err)
	}
	if command.Proof(first(t)) || command.Proof(complete.With("connectors.secureMcp.confirmed", nil)) {
		t.Fatal("the desktop's sign-in stood for the document")
	}
	for name, input := range map[string]string{
		"signed out":    seen("signed_out", build),
		"another build": seen("authenticated", strings.Repeat("b", 64)),
		"nothing seen":  `{"currentStep":"connect","dismissed":true,"signIn":null}`,
	} {
		if command, err := ask(input); err != nil || !command.Finishing || command.Proof(complete) {
			t.Error("complete with", name, err)
		}
	}
	if _, err := ask(`{"currentStep":"connect","dismissed":true,"signIn":null,"complete":true}`); err == nil {
		t.Error("the desktop's own judgement was read")
	}
}
