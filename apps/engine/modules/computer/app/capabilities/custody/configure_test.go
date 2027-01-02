package custody

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestEveryKeyChangeAnswersDoneRefusedOrUnknown(t *testing.T) {
	kept := fmt.Errorf("%w: disk full", repoport.CredentialKept)
	for name, c := range map[string]struct {
		key    string
		script func(*fake)
		status connector.RecordStatus
		code   string
		calls  []string
	}{
		"done": {key: otherKey, status: connector.RecordDone, calls: []string{"begin", "store", "complete"}},
		"running": {
			key:    otherKey,
			script: func(f *fake) { f.running = true },
			status: connector.RecordRefused,
			code:   "CONNECTOR_STOP_REQUIRED",
		},
		"unresolved": {
			key:    otherKey,
			script: func(f *fake) { f.unresolved = true },
			status: connector.RecordRefused,
			code:   "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
		},
		"begin not saved": {
			key:    otherKey,
			script: func(f *fake) { f.answers["begin"] = connector.RecordRefused },
			status: connector.RecordRefused,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"begin"},
		},
		"key kept": {
			key:    otherKey,
			script: func(f *fake) { f.storeErr = kept },
			status: connector.RecordRefused,
			code:   "CONNECTOR_CREDENTIAL_STORE_FAILED",
			calls:  []string{"begin", "store", "release"},
		},
		"key kept, release refused": {
			key: otherKey,
			script: func(f *fake) {
				f.storeErr, f.answers["release"] = kept, connector.RecordRefused
			},
			status: connector.RecordUnknown,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"begin", "store", "release"},
		},
		"key unknown": {
			key:    otherKey,
			script: func(f *fake) { f.storeErr = errors.New("rename") },
			status: connector.RecordUnknown,
			code:   "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
			calls:  []string{"begin", "store"},
		},
		"settlement refused": {
			key:    otherKey,
			script: func(f *fake) { f.answers["complete"] = connector.RecordRefused },
			status: connector.RecordUnknown,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"begin", "store", "complete"},
		},
		"tunnel only": {status: connector.RecordDone, calls: []string{"tunnel", "credential"}},
		"tunnel not saved": {
			script: func(f *fake) { f.answers["tunnel"] = connector.RecordRefused },
			status: connector.RecordRefused,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"tunnel"},
		},
		"tunnel saved, alone": {
			script: func(f *fake) { f.answers["credential"] = connector.RecordRefused },
			status: connector.RecordUnknown,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"tunnel", "credential"},
		},
		"no key": {
			script: func(f *fake) { f.stored = false },
			status: connector.RecordRefused,
			code:   "CONNECTOR_CREDENTIAL_REQUIRED",
			calls:  []string{"credential"},
		},
		"unreadable key": {
			script: func(f *fake) { f.statusErr = errors.New("unsafe") },
			status: connector.RecordRefused,
			code:   "CONNECTOR_CREDENTIAL_STORE_FAILED",
		},
		"short key": {key: "short", status: connector.RecordRefused, code: "SETTINGS_INPUT_INVALID"},
		"no settings": {
			key:    otherKey,
			script: func(f *fake) { f.document, f.answers["begin"] = nil, connector.RecordRefused },
			status: connector.RecordRefused,
			code:   "SETTINGS_WRITE_FAILED",
			calls:  []string{"begin"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := composed(t)
			if c.script != nil {
				c.script(f)
			}
			out := configure(t, s, c.key, nil)
			want(t, out, c.status, c.code)
			if !slices.Equal(f.calls, c.calls) {
				t.Fatal("called", f.calls)
			}
			if strings.Contains(fmt.Sprintf("%+v", out), "fixture-runtime") {
				t.Fatal("the answer holds the key")
			}
		})
	}
}

// A client an earlier core left would go on with the old key: no way to a new
// one begins, stores or settles anything beside it. A tunnel alone is no key.
func TestNoKeyIsChangedBesideAClientThatWasLeft(t *testing.T) {
	for name, retains := range map[string]func(*fake){
		"no fence":              nil,
		"a retained settlement": func(f *fake) { f.answers["complete"] = connector.RecordRefused },
		"a retained release":    func(f *fake) { f.storeErr, f.answers["release"] = repoport.CredentialKept, connector.RecordUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			s, f := composed(t)
			var held *connector.KeyRecovery
			if retains != nil {
				retains(f)
				if held = configure(t, s, otherKey, nil).Recovery; held == nil {
					t.Fatal("nothing is retained")
				}
			}
			f.storeErr, f.answers, f.calls = nil, map[string]connector.RecordStatus{}, nil
			before, key := f.document, f.key
			f.left = true
			for _, setup := range []*Setup{nil, {Recovery: held}} {
				out := configure(t, s, otherKey, setup)
				want(t, out, connector.RecordRefused, "CONNECTOR_ALREADY_RUNNING")
				if !out.Recovery.Same(held) {
					t.Fatal("what is retained changed", out.Recovery)
				}
			}
			if len(f.calls) != 0 || f.document != before || f.key != key {
				t.Fatal("something was written", f.calls)
			}
			if held == nil {
				want(t, configure(t, s, "", nil), connector.RecordDone, "")
			}
			f.left = false
			want(t, configure(t, s, otherKey, nil), connector.RecordDone, "")
		})
	}
}

// A caller that holds the authority already, as saving and connecting does, is
// not asked for it a second time and keeps its own hold.
func TestAHeldKeyChangeAsksForNoReservation(t *testing.T) {
	s, f := composed(t)
	f.refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	secret := connector.NewSecret(firstKey)
	binding := connector.KeyBinding{
		Revision:   7,
		ComputerID: f.document.Text("computer.computerId"),
	}
	out := s.Configure(context.Background(), capabilityport.KeyChange{
		TunnelID: "tunnel_fixture",
		Key:      &secret,
		Binding:  binding,
	})
	if out.Status != connector.RecordDone || f.reserved != 0 {
		t.Fatal(out, f.reserved)
	}
}

func TestTheConnectionIsAnsweredByTheKeyOwner(t *testing.T) {
	ctx := context.Background()
	s, f := composed(t)
	secret := connector.NewSecret(otherKey)
	answer := s.Configure(ctx, capabilityport.KeyChange{
		TunnelID: tunnel,
		Key:      &secret,
		Binding: connector.KeyBinding{
			Revision:   7,
			ComputerID: f.document.Text("computer.computerId"),
		},
	})
	if answer.Status != connector.RecordDone || answer.Document.Count("revision") != 9 || answer.Code != "" || answer.Recovery != nil || f.reserved != 0 {
		t.Fatalf("%+v %d", answer, f.reserved)
	}
	// What the change left can still be settled, and is answered with it.
	s, f = composed(t)
	f.answers["complete"] = connector.RecordRefused
	answer = s.Configure(ctx, capabilityport.KeyChange{
		TunnelID: tunnel,
		Key:      &secret,
		Binding: connector.KeyBinding{
			Revision:   7,
			ComputerID: f.document.Text("computer.computerId"),
		},
	})
	if answer.Status != connector.RecordUnknown || answer.Code != "SETTINGS_WRITE_FAILED" || answer.Recovery == nil || *answer.Recovery.TunnelID != tunnel {
		t.Fatalf("%+v", answer)
	}
}

func TestAReplacementAfterARetainedReleaseAnswersItsPublication(t *testing.T) {
	s, f := composed(t)
	key := connector.NewSecret(otherKey)
	change := capabilityport.KeyChange{
		TunnelID: tunnel,
		Key:      &key,
		Binding: connector.KeyBinding{
			Revision:   7,
			ComputerID: f.document.Text("computer.computerId"),
		},
	}
	f.storeErr, f.answers["release"] = repoport.CredentialKept, connector.RecordUnknown
	owner := s
	lost := owner.Configure(t.Context(), change)
	if lost.Recovery == nil {
		t.Fatal(lost)
	}
	delete(f.answers, "release")
	f.storeErr = nil
	change.Recovery = lost.Recovery
	change.Binding.Revision = lost.Recovery.Revision
	got := owner.Configure(t.Context(), change)
	if got.Status != connector.RecordDone || got.Document.Count("revision") != 11 || got.Document.Count("revision") != f.document.Count("revision") || fenced(f) {
		t.Fatal(got, f.calls)
	}
}

func TestTheProcessIsWhatItsOwnersHold(t *testing.T) {
	for name, state := range map[string]connector.Process{
		"neither":             {},
		"tunnel runs":         {Running: true},
		"an effect is unsure": {Unresolved: true},
	} {
		left := errors.New("a client was left")
		s := &Capability{deps: Deps{Tunnel: clientExit(func(context.Context) error { return left })}}
		if s.absent(context.Background(), state) || (&Capability{}).absent(context.Background(), state) {
			t.Fatal(name, "says that no client was left")
		}
		left = nil
		if s.absent(context.Background(), state) != (!state.Running && !state.Unresolved) {
			t.Fatal(name, "of the absence")
		}
	}
}
