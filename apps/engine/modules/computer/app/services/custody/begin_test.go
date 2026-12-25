package custody

import (
	"context"
	"errors"
	"strings"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func begin(t *testing.T, s *Service, query BeginQuery) *BeginResult {
	t.Helper()
	out, err := s.Begin(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != Done && (out.Prompt != "" || out.Scope != (connector.AppScope{})) {
		t.Fatal("a refusal names a scope or a text", out.Scope, out.Prompt)
	}
	return out
}

func running(t *testing.T) (*Service, *fake) {
	s, f := service(t)
	f.running = true
	return s, f
}

func pending(f *fake) {
	f.document = f.document.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)
}

func TestACheckBeginsWithItsScopeAndItsOneText(t *testing.T) {
	s, f := running(t)
	out := begin(t, s, BeginQuery{})
	want(t, out.Outcome, Done, "")
	if !out.Scope.Same(asked()) {
		t.Fatal(out.Scope)
	}
	if !strings.Contains(out.Prompt, `"Farol"`) || !strings.Contains(out.Prompt, `farol_connector_verify ONCE with challenge "v"`) ||
		!strings.Contains(out.Prompt, `workspaceId "`+folder+`"`) {
		t.Fatal(out.Prompt)
	}
	want(t, begin(t, s, BeginQuery{Scope: &out.Scope}).Outcome, Done, "")
	if len(f.calls) != 0 || f.record != nil {
		t.Fatal("a question wrote", f.calls)
	}
	// What it answered is what the claim grants.
	want(t, claim(t, s, ClaimCommand{Scope: out.Scope}), Done, "")
}

func TestACheckWithoutAFolderReadsTheCatalogue(t *testing.T) {
	s, f := running(t)
	f.document = f.document.With("computer.workspaces", []any{})
	out := begin(t, s, BeginQuery{})
	want(t, out.Outcome, Done, "")
	if out.Scope.WorkspaceID != nil || !strings.Contains(out.Prompt, "farol_connector_verify_catalogue ONCE") {
		t.Fatal(out.Scope, out.Prompt)
	}
}

// The first cause that holds is said: each step is laid over all the ones above
// it.
func TestACheckThatMayNotBeginSaysTheFirstCause(t *testing.T) {
	steps := []struct {
		code  string
		spoil func(*fake)
	}{
		{"CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED", func(f *fake) { f.claimed = true }},
		{"CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE", func(f *fake) { f.claimedErr = errors.New("unsafe") }},
		{"CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN", pending},
		{"CONNECTOR_APP_VERIFICATION_NOT_READY", func(f *fake) { f.running = false }},
		{"CONNECTOR_APP_TARGET_REQUIRED", func(f *fake) { f.document = f.document.With("connectors.secureMcp.chatgptApp", nil) }},
		{"SETTINGS_UNAVAILABLE", func(f *fake) { f.document = nil }},
	}
	s, f := running(t)
	for _, step := range steps {
		step.spoil(f)
		want(t, begin(t, s, BeginQuery{}).Outcome, Refused, step.code)
	}
	if len(f.calls) != 0 {
		t.Fatal("a refusal wrote", f.calls)
	}
}

func TestASeparateCheckBeginsOnlyBesideThePendingOne(t *testing.T) {
	const moved = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	s, f := running(t)
	separate := separateOf(asked()).Scope
	want(t, begin(t, s, BeginQuery{Separate: &separate}).Outcome, Refused, moved)
	pending(f)
	out := begin(t, s, BeginQuery{Separate: &separate})
	want(t, out.Outcome, Done, "")
	want(t, begin(t, s, BeginQuery{Separate: &separate, Scope: &out.Scope}).Outcome, Done, "")
	other := separate
	other.ChallengeSHA256 = receipt
	want(t, begin(t, s, BeginQuery{Separate: &other}).Outcome, Refused, moved)
	f.document = f.document.With("setup.hosts.outcomeUnknown", true)
	want(t, begin(t, s, BeginQuery{Separate: &separate}).Outcome, Refused, moved)
}

// After a wait of the desktop the check may only go on over what it began over.
func TestACheckThatBeganStopsWhenItsScopeMoved(t *testing.T) {
	for label, move := range moves {
		t.Run(label, func(t *testing.T) {
			s, f := running(t)
			scope := begin(t, s, BeginQuery{}).Scope
			f.document = f.document.With(move.path, move.value)
			want(t, begin(t, s, BeginQuery{Scope: &scope}).Outcome, Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
			if len(f.calls) != 0 {
				t.Fatal(f.calls)
			}
		})
	}
	// A client that ended moved no setting.
	s, f := running(t)
	scope := begin(t, s, BeginQuery{}).Scope
	f.running = false
	want(t, begin(t, s, BeginQuery{Scope: &scope}).Outcome, Refused, "CONNECTOR_APP_VERIFICATION_NOT_READY")
	// Another tunnel client that is ready too is another check.
	s, f = running(t)
	scope = begin(t, s, BeginQuery{}).Scope
	f.document = f.document.With("connectors.secureMcp.runtime.runtimeGeneration", receipt).
		With("connectors.secureMcp.challenge.runtimeGeneration", receipt)
	want(t, begin(t, s, BeginQuery{Scope: &scope}).Outcome, Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
	want(t, begin(t, s, BeginQuery{}).Outcome, Done, "")
}
