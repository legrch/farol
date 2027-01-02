package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

var (
	runningBuild = strings.Repeat("c", 64)
	anotherBuild = strings.Repeat("4", 64)
)

func signedIn() SignIn {
	return SignIn{
		State: "authenticated",
		Binding: &Reading{
			DocumentGeneration: 1,
			Sequence:           2,
		},
		Check: &SignInCheck{
			BuildID: runningBuild,
			Binding: Reading{
				DocumentGeneration: 1,
				Sequence:           1,
			},
		},
	}
}

// ready is a document in which every setup step has a current proof.
func ready(t *testing.T) *document.Object {
	t.Helper()
	proof := Verification("chatgpt", 1, nil, "page", runningBuild, "chatgpt-page", documentfixture.Time)
	observed := func(d *document.Object) (*document.Object, error) {
		return Stepped(Bumped(d), "chatgpt", document.PairOf("visited", true), document.PairOf("skipped", false), document.PairOf("configured", true),
			document.PairOf("reachable", "reachable"), document.PairOf("verified", proof), document.PairOf("needsAction", nil),
			document.PairOf("unavailable", nil), document.PairOf("outcomeUnknown", false), document.PairOf("observedAt", documentfixture.Time)), nil
	}
	return documentfixture.Made(t, observed, documentfixture.Rich(t))
}

func TestCompleteIsEveryStepOfTheRunningBuild(t *testing.T) {
	d := ready(t)
	if !Complete(d, signedIn(), runningBuild) {
		t.Fatal("a complete setup")
	}
	if Complete(d, signedIn(), "") || Complete(d, signedIn(), anotherBuild) {
		t.Fatal("complete for another build")
	}
	for path, value := range map[string]any{
		"computer.pendingEdit": document.New(),
		"computer.generation":  5.0,
		"computer.workspaces":  []any{},

		"setup.chatgpt.outcomeUnknown":   true,
		"setup.chatgpt.verified":         nil,
		"setup.chatgpt.verified.buildId": anotherBuild,
		"setup.chatgpt.reachable":        "unknown",

		"setup.computer.outcomeUnknown":          true,
		"setup.computer.verified":                nil,
		"setup.computer.verified.buildId":        anotherBuild,
		"setup.computer.verified.configRevision": 3.0,
		"setup.computer.verified.workspaceId":    "00000000-0000-4000-8000-000000000003",

		"connectors.secureMcp.tunnelClient":                   nil,
		"connectors.secureMcp.tunnelId":                       nil,
		"connectors.secureMcp.credential":                     "missing",
		"connectors.secureMcp.generation":                     4.0,
		"connectors.secureMcp.runtime":                        nil,
		"connectors.secureMcp.runtime.state":                  "outcome_unknown",
		"connectors.secureMcp.runtime.buildId":                anotherBuild,
		"connectors.secureMcp.runtime.computerGeneration":     3.0,
		"connectors.secureMcp.runtime.connectorGeneration":    2.0,
		"connectors.secureMcp.chatgptApp":                     nil,
		"connectors.secureMcp.chatgptApp.tunnelId":            "tunnel_other",
		"connectors.secureMcp.chatgptApp.connectorGeneration": 2.0,

		"connectors.secureMcp.confirmed":                     nil,
		"connectors.secureMcp.confirmed.tunnelId":            "tunnel_other",
		"connectors.secureMcp.confirmed.connectorGeneration": 2.0,

		"setup.connect.outcomeUnknown": true,
	} {
		if Complete(d.With(path, value), signedIn(), runningBuild) {
			t.Errorf("complete with %s as %v", path, value)
		}
	}
}

func TestCompleteNeedsTheSignInTheDesktopSees(t *testing.T) {
	d := ready(t)
	for name, change := range map[string]func(*SignIn){
		"nothing seen":      func(s *SignIn) { *s = SignIn{} },
		"signed out":        func(s *SignIn) { s.State = "signed_out" },
		"not known":         func(s *SignIn) { s.State, s.Binding = "unknown", nil },
		"no page":           func(s *SignIn) { s.Binding = nil },
		"no check":          func(s *SignIn) { s.Check = nil },
		"an earlier build":  func(s *SignIn) { s.Check.BuildID = anotherBuild },
		"another document":  func(s *SignIn) { s.Binding.DocumentGeneration = 2 },
		"before the check":  func(s *SignIn) { s.Binding.Sequence = 0 },
		"an older document": func(s *SignIn) { s.Check.Binding.DocumentGeneration = 0 },
	} {
		seen := signedIn()
		if change(&seen); Complete(d, seen, runningBuild) {
			t.Error("complete with", name)
		}
	}
	seen := signedIn()
	if seen.Binding.Sequence = 1; !Complete(d, seen, runningBuild) {
		t.Error("the check's own read is current")
	}
}

func TestCompleteNeedsACurrentCheckOfEveryFolder(t *testing.T) {
	d := ready(t)
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	with := func(folders ...any) *document.Object { return d.With("computer.workspaces", folders) }
	for path, value := range map[string]any{
		"accessCheck":                     nil,
		"accessCheck.buildId":             anotherBuild,
		"accessCheck.computerGeneration":  3.0,
		"accessCheck.rootIdentity.device": "9",
		"accessCheck.rootIdentity.inode":  "9",
	} {
		if Complete(with(folder.With(path, value)), signedIn(), runningBuild) {
			t.Errorf("complete with %s as %v", path, value)
		}
	}
	if Complete(with(folder.Without("rootIdentity")), signedIn(), runningBuild) {
		t.Error("complete with a folder bound to no identity")
	}
	second := folder.With("workspaceId", "00000000-0000-4000-8000-000000000003")
	if !Complete(with(folder, second), signedIn(), runningBuild) || Complete(with(folder, second.With("accessCheck", nil)), signedIn(), runningBuild) {
		t.Error("the second folder")
	}
	// A folder saved before folders had checks stands on the verification that
	// named it, and lends it to no other.
	older := folder.Without("accessCheck")
	if !Complete(with(older), signedIn(), runningBuild) {
		t.Error("the verified folder of an older profile")
	}
	if Complete(with(older).With("setup.computer.reachable", "unknown"), signedIn(), runningBuild) ||
		Complete(with(older, second.Without("accessCheck")), signedIn(), runningBuild) {
		t.Error("a folder without a check of its own")
	}
}

// What the desktop states of the sign-in is read by its names, and nothing stated
// saw nothing.
func TestAStatedSignInIsRead(t *testing.T) {
	stated, err := document.Decode([]byte(`{"state":"authenticated","binding":{"documentGeneration":3,"sequence":5},"check":{"buildId":"b","binding":{"documentGeneration":3,"sequence":4}}}`))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := stated.(*document.Object)
	if seen, err := SignInOf(object); err != nil || !seen.stands("b") || seen.Binding.Sequence != 5 {
		t.Fatal(seen, err)
	}
	if seen, err := SignInOf(nil); err != nil || seen != (SignIn{}) {
		t.Fatal(seen, err)
	}
}

func TestSteps(t *testing.T) {
	for mask := 0; mask < 16; mask++ {
		d := ready(t)
		if mask&1 == 0 {
			d = d.With("setup.chatgpt.verified", nil)
		}
		if mask&2 == 0 {
			d = d.With("setup.computer.verified", nil)
		}
		if mask&4 == 0 {
			d = d.With("connectors.secureMcp.runtime", nil)
		}
		if mask&8 == 0 {
			d = d.With("connectors.secureMcp.confirmed", nil)
		}
		want := Steps{mask&1 != 0, mask&2 != 0, mask&4 != 0, mask&12 == 12}
		if got := Assess(d, runningBuild); got != want || Complete(d, signedIn(), runningBuild) != (mask == 15) {
			t.Errorf("mask %d: %+v want %+v", mask, got, want)
		}
	}
}

func TestChangingTheAppEndsOnlyAttachment(t *testing.T) {
	changed := documentfixture.Made(t, Recorded(func(s connector.Settings) (connector.Delta, error) {
		app := *s.Connector.ChatGPTApp
		app.Name = "Office Mac"
		return connector.SelectApp(s, app)
	}), ready(t))
	if got := Assess(changed, runningBuild); got != (Steps{
		Signin:     true,
		Folders:    true,
		Connection: true,
	}) {
		t.Fatal(got)
	}
}
