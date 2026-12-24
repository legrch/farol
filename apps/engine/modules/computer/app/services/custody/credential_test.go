package custody

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func configure(t *testing.T, s *Service, key string, setup *Setup) *ConfigureResult {
	t.Helper()
	command := ConfigureCommand{TunnelID: tunnel, Setup: setup}
	if key != "" {
		secret := connector.NewSecret(key)
		command.Key = &secret
	}
	out, err := s.Configure(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func want(t *testing.T, out Outcome, status Status, code string) {
	t.Helper()
	if out.Status != status || out.Code != code {
		t.Fatalf("answered %d %q, want %d %q", out.Status, out.Code, status, code)
	}
}

func TestEveryKeyChangeAnswersDoneRefusedOrUnknown(t *testing.T) {
	kept := fmt.Errorf("%w: disk full", repo.CredentialKept)
	for name, c := range map[string]struct {
		key    string
		script func(*fake)
		status Status
		code   string
		calls  []string
	}{
		"done":            {key: otherKey, status: Done, calls: []string{"begin", "store", "complete"}},
		"running":         {key: otherKey, script: func(f *fake) { f.running = true }, status: Refused, code: "CONNECTOR_STOP_REQUIRED"},
		"unresolved":      {key: otherKey, script: func(f *fake) { f.unresolved = true }, status: Refused, code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"begin not saved": {key: otherKey, script: func(f *fake) { f.answers["begin"] = capability.RecordRefused }, status: Refused, code: "SETTINGS_WRITE_FAILED", calls: []string{"begin"}},
		"key kept":        {key: otherKey, script: func(f *fake) { f.storeErr = kept }, status: Refused, code: "CONNECTOR_CREDENTIAL_STORE_FAILED", calls: []string{"begin", "store", "release"}},
		"key kept, release refused": {key: otherKey, script: func(f *fake) {
			f.storeErr, f.answers["release"] = kept, capability.RecordRefused
		}, status: Unknown, code: "SETTINGS_WRITE_FAILED", calls: []string{"begin", "store", "release"}},
		"key unknown": {key: otherKey, script: func(f *fake) { f.storeErr = errors.New("rename") }, status: Unknown, code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", calls: []string{"begin", "store"}},
		"settlement refused": {key: otherKey, script: func(f *fake) { f.answers["complete"] = capability.RecordRefused },
			status: Unknown, code: "SETTINGS_WRITE_FAILED", calls: []string{"begin", "store", "complete"}},
		"tunnel only":         {status: Done, calls: []string{"tunnel", "credential"}},
		"tunnel not saved":    {script: func(f *fake) { f.answers["tunnel"] = capability.RecordRefused }, status: Refused, code: "SETTINGS_WRITE_FAILED", calls: []string{"tunnel"}},
		"tunnel saved, alone": {script: func(f *fake) { f.answers["credential"] = capability.RecordRefused }, status: Unknown, code: "SETTINGS_WRITE_FAILED", calls: []string{"tunnel", "credential"}},
		"no key": {script: func(f *fake) { f.stored = false }, status: Refused, code: "CONNECTOR_CREDENTIAL_REQUIRED",
			calls: []string{"credential"}},
		"unreadable key": {script: func(f *fake) { f.statusErr = errors.New("unsafe") }, status: Refused, code: "CONNECTOR_CREDENTIAL_STORE_FAILED"},
		"short key":      {key: "short", status: Refused, code: "SETTINGS_INPUT_INVALID"},
		"no settings": {key: otherKey, script: func(f *fake) { f.document, f.answers["begin"] = nil, capability.RecordRefused },
			status: Refused, code: "SETTINGS_WRITE_FAILED", calls: []string{"begin"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			if c.script != nil {
				c.script(f)
			}
			out := configure(t, s, c.key, nil)
			want(t, out.Outcome, c.status, c.code)
			if !slices.Equal(f.calls, c.calls) {
				t.Fatal("called", f.calls)
			}
			if strings.Contains(fmt.Sprintf("%+v", out), "fixture-runtime") {
				t.Fatal("the answer holds the key")
			}
		})
	}
}

func TestOnlyTheFencedChangeSettlesAKey(t *testing.T) {
	s, f := service(t)
	f.answers["complete"] = capability.RecordRefused
	first := configure(t, s, otherKey, nil)
	if first.Recovery == nil || *first.Recovery.TunnelID != tunnel {
		t.Fatal("the settlement is retained", first.Recovery)
	}
	delete(f.answers, "complete")
	f.calls = nil
	for label, key := range map[string]string{"another key": firstKey, "no key": ""} {
		out := configure(t, s, key, nil)
		want(t, out.Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
		if out.Recovery == nil || len(f.calls) != 0 {
			t.Fatal(label, "reached an owner", f.calls)
		}
	}
	secret := connector.NewSecret(otherKey)
	moved, err := s.Configure(context.Background(), ConfigureCommand{TunnelID: "tunnel_other", Key: &secret})
	if err != nil {
		t.Fatal(err)
	}
	want(t, moved.Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	// The file must still hold that key.
	f.key = firstKey
	want(t, configure(t, s, otherKey, nil).Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	f.key, f.calls = otherKey, nil
	settled := configure(t, s, otherKey, nil)
	want(t, settled.Outcome, Done, "")
	if settled.Recovery != nil || !slices.Equal(f.calls, []string{"digest", "complete"}) {
		t.Fatal("the key was submitted again", f.calls)
	}
}

func TestASetupSaveNamesTheRecoveryItSettles(t *testing.T) {
	s, f := service(t)
	f.answers["complete"] = capability.RecordRefused
	held := configure(t, s, otherKey, nil).Recovery
	delete(f.answers, "complete")
	want(t, configure(t, s, otherKey, &Setup{}).Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	stale := *held
	stale.Revision++
	want(t, configure(t, s, otherKey, &Setup{Recovery: &stale}).Outcome, Refused, "CONNECTOR_RECOVERY_STALE")
	want(t, configure(t, s, otherKey, &Setup{Recovery: held}).Outcome, Done, "")
	want(t, configure(t, s, otherKey, &Setup{Recovery: held}).Outcome, Refused, "CONNECTOR_RECOVERY_STALE")
}

// A client an earlier core left would go on with the old key: no way to a new
// one begins, stores or settles anything beside it. A tunnel alone is no key.
func TestNoKeyIsChangedBesideAClientThatWasLeft(t *testing.T) {
	for name, retains := range map[string]func(*fake){
		"no fence":              nil,
		"a retained settlement": func(f *fake) { f.answers["complete"] = capability.RecordRefused },
		"a retained release":    func(f *fake) { f.storeErr, f.answers["release"] = repo.CredentialKept, capability.RecordUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			var held *Recovery
			if retains != nil {
				retains(f)
				if held = configure(t, s, otherKey, nil).Recovery; held == nil {
					t.Fatal("nothing is retained")
				}
			}
			f.storeErr, f.answers, f.calls = nil, map[string]capability.RecordStatus{}, nil
			before, key := f.document, f.key
			f.left = true
			for _, setup := range []*Setup{nil, {Recovery: held}} {
				out := configure(t, s, otherKey, setup)
				want(t, out.Outcome, Refused, "CONNECTOR_ALREADY_RUNNING")
				if !out.Recovery.same(held) {
					t.Fatal("what is retained changed", out.Recovery)
				}
			}
			if len(f.calls) != 0 || f.document != before || f.key != key {
				t.Fatal("something was written", f.calls)
			}
			if held == nil {
				want(t, configure(t, s, "", nil).Outcome, Done, "")
			}
			f.left = false
			want(t, configure(t, s, otherKey, nil).Outcome, Done, "")
		})
	}
}

func TestAKeyChangeOutlivesItsCaller(t *testing.T) {
	s, f := service(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.beforeStore = cancel
	secret := connector.NewSecret(otherKey)
	out, err := s.Configure(ctx, ConfigureCommand{TunnelID: tunnel, Key: &secret})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out.Outcome, Done, "")
}

// The authority's reservation is asked before anything of the key, held through
// the change and released after it; a refusal is the answer and touches
// nothing.
func TestAKeyChangeHoldsTheAuthority(t *testing.T) {
	s, f := service(t)
	command := ConfigureCommand{TunnelID: "tunnel_fixture"}
	f.refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	out, err := s.Configure(context.Background(), command)
	if err != nil || out.Status != Refused || out.Code != f.refusal || len(f.calls) != 0 {
		t.Fatal(out, err, f.calls)
	}
	f.refusal = ""
	during := 0
	f.beforeStore = func() { during = f.reserved }
	secret := connector.NewSecret(firstKey)
	command.Key = &secret
	if out, err = s.Configure(context.Background(), command); err != nil || out.Status != Done || during != 1 || f.reserved != 0 {
		t.Fatal(out, err, during, f.reserved)
	}
}

// A caller that holds the authority already, as saving and connecting does, is
// not asked for it a second time and keeps its own hold.
func TestAHeldKeyChangeAsksForNoReservation(t *testing.T) {
	s, f := service(t)
	f.refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	secret := connector.NewSecret(firstKey)
	out, err := s.Configure(context.Background(), ConfigureCommand{TunnelID: "tunnel_fixture", Key: &secret, Held: true})
	if err != nil || out.Status != Done || f.reserved != 0 {
		t.Fatal(out, err, f.reserved)
	}
}
