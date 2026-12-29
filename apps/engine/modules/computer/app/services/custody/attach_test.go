package custody

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func proven(f *fake) {
	workspace := folder
	f.running = true
	f.proof = &capability.VerificationProof{ChallengeSHA256: challenge, WorkspaceID: &workspace, BuildID: build,
		ConnectorGeneration: "2", ReceiptSHA256: receipt}
}

func attach(t *testing.T, s *Service, command AttachCommand) *AttachResult {
	t.Helper()
	out, err := s.Attach(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAProofIsRecordedOnceAndAnsweredAgain(t *testing.T) {
	s, f := service(t)
	proven(f)
	scope := asked()
	for range 2 {
		out := attach(t, s, AttachCommand{Scope: &scope, Wanted: &connector.Wanted{WorkspaceID: scope.WorkspaceID}})
		want(t, out.Outcome, Done, "")
		if out.Evidence == nil || out.Evidence.ReceiptSHA256 != receipt || *out.Evidence.WorkspaceID != folder {
			t.Fatal(out.Evidence)
		}
	}
	if !slices.Equal(f.calls, []string{"proof", "attach"}) {
		t.Fatal(f.calls)
	}
	if f.scoped == nil || !f.scoped.Same(scope) {
		t.Fatal("the writer was not given the scope", f.scoped)
	}
}

// A Stop withdraws the check even where its attachment stands already.
func TestAWithdrawnCheckIsNotAnsweredWithTheStandingAttachment(t *testing.T) {
	s, f := service(t)
	proven(f)
	scope := asked()
	command := AttachCommand{Scope: &scope, Wanted: &connector.Wanted{WorkspaceID: scope.WorkspaceID}}
	want(t, attach(t, s, command).Outcome, Done, "")
	command.Admit = func() bool { return false }
	out := attach(t, s, command)
	want(t, out.Outcome, Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
	if out.Evidence != nil {
		t.Fatal(out.Evidence)
	}
}

func TestADocumentThatMovedWhileTheProofWasReadRecordsNothing(t *testing.T) {
	for label, path := range map[string]string{
		"computer":  "computer.generation",
		"connector": "connectors.secureMcp.generation",
		"runtime":   "connectors.secureMcp.runtime.runtimeGeneration",
		"challenge": "connectors.secureMcp.challenge.challengeSha256",
	} {
		s, f := service(t)
		proven(f)
		f.onProof = func() {
			var value any = uint64(9)
			if label == "runtime" || label == "challenge" {
				value = receipt
			}
			f.document = f.document.With(path, value)
		}
		out := attach(t, s, AttachCommand{})
		if out.Status != Refused || out.Code != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" || out.Evidence != nil {
			t.Fatal(label, out.Code)
		}
		if !slices.Equal(f.calls, []string{"proof"}) {
			t.Fatal(label, f.calls)
		}
	}
	// The scope is asked again too: the app choice is part of it alone.
	s, f := service(t)
	proven(f)
	scope := asked()
	f.onProof = func() { f.document = f.document.With("connectors.secureMcp.chatgptApp.name", "Other") }
	want(t, attach(t, s, AttachCommand{Scope: &scope}).Outcome, Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
}

func TestOnlyTheAskedProofIsRecorded(t *testing.T) {
	for name, c := range map[string]struct {
		script func(*fake)
		status Status
		code   string
	}{
		"no settings":      {script: func(f *fake) { f.document = nil }, status: Refused, code: "SETTINGS_UNAVAILABLE"},
		"stopped":          {script: func(f *fake) { f.running = false }, status: Refused, code: "CONNECTOR_CHALLENGE_UNAVAILABLE"},
		"unreadable":       {script: func(f *fake) { f.proofErr = errors.New("lost") }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"absent":           {script: func(f *fake) { f.proof = nil }, status: Refused, code: "CONNECTOR_ATTACHMENT_NOT_FOUND"},
		"no receipt":       {script: func(f *fake) { f.proof.ReceiptSHA256 = "" }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"other challenge":  {script: func(f *fake) { f.proof.ChallengeSHA256 = receipt }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"other build":      {script: func(f *fake) { f.proof.BuildID = receipt }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"other connector":  {script: func(f *fake) { f.proof.ConnectorGeneration = "3" }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"catalogue":        {script: func(f *fake) { f.proof.WorkspaceID = nil }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
		"write refused":    {script: func(f *fake) { f.answers["attach"] = connector.RecordRefused }, status: Refused, code: "SETTINGS_WRITE_FAILED"},
		"write unknown":    {script: func(f *fake) { f.answers["attach"] = connector.RecordUnknown }, status: Unknown, code: "SETTINGS_WRITE_FAILED"},
		"other workspaces": {script: func(f *fake) { f.document = f.document.With("computer.generation", uint64(4)) }, status: Refused, code: "CONNECTOR_ATTACHMENT_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			proven(f)
			c.script(f)
			out := attach(t, s, AttachCommand{})
			want(t, out.Outcome, c.status, c.code)
			if out.Evidence != nil {
				t.Fatal("evidence without a record")
			}
		})
	}
	s, f := service(t)
	proven(f)
	want(t, attach(t, s, AttachCommand{Wanted: &connector.Wanted{}}).Outcome, Refused, "CONNECTOR_ATTACHMENT_INVALID")
}
