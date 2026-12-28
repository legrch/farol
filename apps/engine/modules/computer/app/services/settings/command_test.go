package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// first is a document with nothing set up.
func first(t *testing.T) *document.Object {
	t.Helper()
	d, err := document.Default(computerID)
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
		{"codexHostFailure", `{"failure":"failed"}`},
		{"clearCodexHost", `{"also":1}`},
		{"keep", `{"also":1}`},
		{"codexRoute", `{}`},
		// Another text would be saved in the place of half of a pair.
		{"rename", `{"name":"a\ud83d"}`},
		{"codexHost", string(checked(`/x/codex\ud83d`, digest, "").Input)},
	} {
		if command, err := (Asked{Kind: row.kind, Input: []byte(row.input)}).Command(""); err == nil || command.change() != nil {
			t.Errorf("%s %s was read", row.kind, row.input)
		}
	}
}

// A pair is one character, and an escape that a path only spells is none.
func TestAPathWithAPairIsReadAsItIs(t *testing.T) {
	for _, path := range []string{`/x/\ud83d\ude00`, `/x/\\ud83d`} {
		if _, err := checked(path, strings.Repeat("a", 64), "").Command(""); err != nil {
			t.Error(path, err)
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

// handedOver is a document whose saved Codex has a proven handoff.
func handedOver(t *testing.T) *document.Object {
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
		asked       func(*ChangeCommand) bool
	}{
		{"rename", `{"name":" Mac "}`, func(c *ChangeCommand) bool { return c.Rule != nil && c.Edit == nil && !c.SkipUnchanged }},
		{"access", `{"workspaceId":"w","access":"read"}`, func(c *ChangeCommand) bool { return c.SkipUnchanged }},
		{"capture", `{}`, func(c *ChangeCommand) bool { return c.SkipUnchanged }},
		{"beginCredential", `{}`, func(c *ChangeCommand) bool { return c.Holds != nil }},
		{"releaseCredential", `{"generation":1,"revision":2}`, func(c *ChangeCommand) bool { return c.Settle }},
		{"clearPending", `{}`, func(c *ChangeCommand) bool { return c.Proven && c.Require == nil }},
		{"attach", `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
			func(c *ChangeCommand) bool { return c.Proven && c.Require != nil }},
		// A signed-in page alone proves nothing over a document with nothing set up.
		{"journey", `{"currentStep":"verify","dismissed":true,"signIn":` + signedIn + `}`,
			func(c *ChangeCommand) bool { return c.Edit != nil && c.Finishing && !c.Proof(document.New()) }},
		{"journey", `{"currentStep":"verify","dismissed":false,"signIn":null}`,
			func(c *ChangeCommand) bool { return !c.Finishing && !c.Proof(document.New()) }},
		{"clearCodexRoute", `{}`, func(c *ChangeCommand) bool { return c.Edit != nil && c.Supersedes }},
		{"keep", `{}`, func(c *ChangeCommand) bool {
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
			func(c *ChangeCommand) bool {
				_, err := c.Rule(handedOver(t))
				return c.Host && c.Edit == nil && errors.Is(err, settings.HostIncompatible) &&
					errors.Is(c.Saved(handedOver(t)), settings.HostIncompatible)
			}},
		{"codexHost", `{"executablePath":"/y/codex","selectedPath":"/y/codex","missingPath":"/x/codex","executableSha256":"` + digest +
			`","version":"1.2.4","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
			func(c *ChangeCommand) bool {
				next, err := c.Rule(handedOver(t))
				return err == nil && next.Text("nativeHosts.codex.executablePath") == "/y/codex" && c.Saved(handedOver(t)) == nil
			}},
		{"codexHostFailure", `{"failure":"unreachable","selectedPath":"/y/codex","canonicalPath":"/y/codex"}`,
			func(c *ChangeCommand) bool {
				held := handedOver(t)
				next, err := c.Rule(held)
				return c.Host && c.SkipUnchanged && err == nil && next == held
			}},
		{"codexHostFailure", `{"failure":"unreachable","selectedPath":"/y/link","canonicalPath":"/x/codex"}`,
			func(c *ChangeCommand) bool {
				held := handedOver(t)
				next, err := c.Rule(held)
				return err == nil && next != held
			}},
		{"clearCodexHost", `{}`, func(c *ChangeCommand) bool { return c.Host }},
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
			"challenge":null,"attachment":{"tunnelId":"t","workspaceId":"#F","connectorGeneration":1,"computerGeneration":1,
				"runtimeGeneration":"r","buildId":"#B","challengeSha256":"c"}}},
		"setup":{"chatgpt":{"reachable":"reachable","verified":{"buildId":"#B"}},
			"computer":{"reachable":"reachable","verified":{"buildId":"#B","configRevision":1,"workspaceId":"#F"}},
			"connect":{"verified":{"buildId":"#B","configRevision":1,"workspaceId":"#F","runtimeGeneration":"r"}}}}`)))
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
	ask := func(input string) (ChangeCommand, error) {
		return (Asked{Kind: "journey", Input: []byte(input)}).Command(build)
	}
	complete, seen := setUp(t, build), signedInFinish
	command, err := ask(seen("authenticated", build))
	if err != nil || !command.Finishing || !command.Proof(complete) {
		t.Fatal("a complete setup", err)
	}
	if command.Proof(first(t)) || command.Proof(complete.With("connectors.secureMcp.attachment", nil)) {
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

// finished is a document that can be saved, of a setup that the build of verified
// has completed.
func finished(t *testing.T) *document.Object {
	t.Helper()
	const at = `"2026-10-04T09:00:00.000Z"`
	build, digest := `"`+strings.Repeat("c", 64)+`"`, `"`+strings.Repeat("d", 64)+`"`
	saved := verified(t).With("setup.chatgpt.reachable", "reachable")
	for member, text := range map[string]string{
		"connectors.secureMcp.tunnelId":   `"t"`,
		"connectors.secureMcp.credential": `"stored"`,
		"connectors.secureMcp.tunnelClient": `{"executablePath":"/x","executableSha256":` + digest +
			`,"version":"1.0.0","protocol":"openai-tunnel-client/v1","verifiedAt":` + at + `}`,
		"connectors.secureMcp.chatgptApp": `{"name":"Farol","tunnelId":"t","connectorGeneration":1}`,
		"connectors.secureMcp.runtime": `{"state":"ready","connectorGeneration":1,"runtimeGeneration":` + digest +
			`,"computerGeneration":1,"buildId":` + build + `,"observedAt":` + at + `}`,
		"connectors.secureMcp.attachment": `{"tunnelId":"t","workspaceId":"` + folderID + `","connectorGeneration":1,"runtimeGeneration":` + digest +
			`,"computerGeneration":1,"buildId":` + build + `,"challengeSha256":` + digest + `,"receiptSha256":` + digest + `,"verifiedAt":` + at + `}`,
		"setup.chatgpt.verified": `{"profile":"p","configRevision":1,"workspaceId":null,"runtimeGeneration":"r","buildId":` + build + `,"protocol":"p","verifiedAt":` + at + `}`,
		"setup.connect.verified": `{"profile":"p","configRevision":1,"workspaceId":"` + folderID + `","runtimeGeneration":` + digest +
			`,"buildId":` + build + `,"protocol":"p","verifiedAt":` + at + `}`,
	} {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(member, err)
		}
		saved = saved.With(member, value)
	}
	saved, err := document.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// The build that judges a recorded Finish is the running one, which the service is
// told and no request names.
func TestARecordedFinishIsJudgedUnderTheRunningBuild(t *testing.T) {
	build := strings.Repeat("c", 64)
	finish := RecordCommand{Asked: Asked{Kind: "journey", Input: []byte(signedInFinish("authenticated", build))}}
	for running, judged := range map[string]bool{build: true, strings.Repeat("b", 64): false, "": false} {
		s, _ := open(t, finished(t))
		s.deps.BuildID = running
		result, err := s.Record(t.Context(), finish)
		if err != nil {
			t.Fatal(err)
		}
		status, code := Refused, "SETUP_INCOMPLETE"
		if judged {
			status, code = Done, ""
		}
		if result.Status != status || result.Code != code || result.Document.Flag("setup.journey.dismissed") != judged {
			t.Errorf("under %.1s: %+v", running, result.Outcome)
		}
	}
}

// The desktop records what it measured and what the owner prefers. Every other
// change is refused here however well its input reads, one nobody listed too:
// the authority's owner makes what a command of the authority applies, and the
// owners of the key, the connector and the edits make theirs.
func TestOnlyWhatTheDesktopRecordsIsReadFromIt(t *testing.T) {
	digest := strings.Repeat("a", 64)
	const folder, identity = `"workspaceId":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"`, `"rootIdentity":{"device":"1","inode":"2"}`
	recorded := map[string]string{
		"capture": `{}`, "general": "", "visitStep": `{"step":"chatgpt"}`, "journey": `{"currentStep":"verify","dismissed":false,"signIn":null}`,
		"observeChatGpt": `{"observation":{"state":"signed_out"},"preserve":false}`,
		"selectClient":   `{"executablePath":"/x","executableSha256":"` + digest + `","version":"1.0.0","protocol":"openai-tunnel-client/v1"}`,
		"selectApp":      `{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":1}`,
		"codexHost":      "", "codexHostFailure": `{"failure":"unreachable"}`,
	}
	applied := map[string]string{
		"rename": `{"name":"A"}`, "remove": `{` + folder + `}`, "exclude": `{` + folder + `,"excludedPaths":[]}`,
		"access": `{` + folder + `,"access":"write"}`, "history": `{` + folder + `,"approved":true}`, "commands": `{"commands":"workspace"}`,
		"policy": `{"filePolicy":"approved-roots-v1"}`, "clearCodexHost": `{}`, "clearCodexRoute": `{}`, "keep": `{}`,
		// These two have both ways.
		"codexHost": "", "codexHostFailure": `{"failure":"unreachable"}`,
	}
	others := map[string]string{
		"add":    `{"id":"i","home":"/h","root":"/r","label":"l","access":"write",` + identity + `}`,
		"verify": `{` + folder + `,"profile":"p","runtimeGeneration":"g","buildId":"` + digest + `","protocol":"p","checkedAt":"","verifiedAt":"",` + identity + `}`,
		"bind":   `{` + folder + `,"expectedRevision":1,"expectedRoot":"/r",` + identity + `}`,
		"check":  `{` + folder + `,"expectedGeneration":1,"buildId":"` + digest + `",` + identity + `,"success":true,"at":""}`,
		"drift":  `{"drifted":[]}`, "uncertain": `{` + folder + `}`,
		"observeRuntime": `{"state":"ready","runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest + `"}`,
		"prepareChallenge": `{"challenge":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","runtimeGeneration":"` + digest +
			`","computerGeneration":1,"buildId":"` + digest + `"}`,
		"publishStop":  `{"purpose":"stop"}`,
		"selectTunnel": `{"tunnelId":"tunnel_fixture"}`, "recordCredential": `{"credential":"stored"}`, "beginCredential": `{}`,
		"completeCredential": `{"tunnelId":"tunnel_fixture","generation":1,"revision":2}`, "releaseCredential": `{"generation":1,"revision":2}`,
		"recordPending": `{"runtimeGeneration":"` + digest + `"}`, "clearPending": `{}`,
		"attach": `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
	}
	kinds := map[string]bool{}
	for kind := range ruled {
		kinds[kind] = true
	}
	for kind := range edits {
		kinds[kind] = true
	}
	for kind := range kinds {
		input, records := recorded[kind]
		theirs, applies := applied[kind]
		if !records && applies {
			input = theirs
		} else if other, listed := others[kind]; listed {
			input = other
		} else if !records {
			t.Error("a change no test names", kind)
		}
		if applies != admission.Applied(kind) {
			t.Error("applied by a command of the authority:", kind, !applies)
		}
		if input == "" {
			continue
		}
		if _, err := (Asked{Kind: kind, Input: []byte(input)}).Command(""); err != nil {
			t.Fatal(kind, "is not the input the change reads:", err)
		}
		s, w := open(t, first(t))
		result, err := s.Record(t.Context(), RecordCommand{Asked: Asked{Kind: kind, Now: "2026-12-23T00:00:00.000Z", Input: []byte(input)}})
		if err != nil {
			t.Fatal(kind, err)
		}
		if refused := result.Status == Refused && result.Code == "SETTINGS_INPUT_INVALID"; refused == records || refused && w.order() != "" {
			t.Errorf("%s is recorded: %v, %+v", kind, !refused, result.Outcome)
		}
	}
	// Whatever is added to the kinds is refused until it is named here too.
	for kind := range recordable {
		if _, listed := recorded[kind]; !listed {
			t.Error("the desktop records a kind no test names:", kind)
		}
	}
}

// While an update holds the authority no record is made, and the refused one is
// asked for again.
func TestAnUpdateKeepsARecordOut(t *testing.T) {
	s, w := open(t, first(t))
	under, held := 0, true
	s.deps.Work = func() (func(), bool) {
		if held {
			return nil, false
		}
		under++
		return func() {
			if w.file.Text("general.openAtLaunch") != "activity" {
				t.Error("left before the record was made")
			}
			under--
		}, true
	}
	general := RecordCommand{Asked: Asked{Kind: "general", Now: "2026-12-25T00:00:00.000Z",
		Input: []byte(`{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`)}}
	record := func() Outcome {
		t.Helper()
		result, err := s.Record(t.Context(), general)
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	outcome(t, record(), Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	if got := w.order(); got != "" {
		t.Fatal(got)
	}
	// An input that is no change is refused as one, whoever holds what.
	result, err := s.Record(t.Context(), RecordCommand{Asked: Asked{Kind: "general", Input: []byte(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, result.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	held = false
	outcome(t, record(), Done, "")
	if under != 0 || w.file.Text("general.openAtLaunch") != "activity" {
		t.Fatal(under, w.file.Text("general.openAtLaunch"))
	}
}
