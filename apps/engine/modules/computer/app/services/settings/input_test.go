package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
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

func TestInvalidChangeHasNoCommand(t *testing.T) {
	asked := Asked{Kind: "rename", Input: []byte("{}")}
	if command, err := asked.Command(""); err != request.ErrInput || command.change() != nil {
		t.Fatal(command, err)
	}
	if change, err := asked.Decided(); err != request.ErrInput || change != nil {
		t.Fatal(change, err)
	}
}
