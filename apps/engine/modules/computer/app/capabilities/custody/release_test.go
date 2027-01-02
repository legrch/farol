package custody

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestOnlyTheFencedChangeSettlesAKey(t *testing.T) {
	s, f := composed(t)
	f.answers["complete"] = connector.RecordRefused
	first := configure(t, s, otherKey, nil)
	if first.Recovery == nil || *first.Recovery.TunnelID != tunnel {
		t.Fatal("the settlement is retained", first.Recovery)
	}
	delete(f.answers, "complete")
	f.calls = nil
	for label, key := range map[string]string{
		"another key": firstKey,
		"no key":      "",
	} {
		out := configure(t, s, key, nil)
		want(t, out, connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
		if out.Recovery == nil || len(f.calls) != 0 {
			t.Fatal(label, "reached an owner", f.calls)
		}
	}
	secret := connector.NewSecret(otherKey)
	moved := s.Change(context.Background(), asked("tunnel_other", &secret, nil))
	want(t, moved, connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	// The file must still hold that key.
	f.key = firstKey
	want(t, configure(t, s, otherKey, nil), connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	f.key, f.calls = otherKey, nil
	settled := configure(t, s, otherKey, nil)
	want(t, settled, connector.RecordDone, "")
	if settled.Recovery != nil || !slices.Equal(f.calls, []string{"digest", "complete"}) {
		t.Fatal("the key was submitted again", f.calls)
	}
}

func TestASetupSaveNamesTheRecoveryItSettles(t *testing.T) {
	s, f := composed(t)
	f.answers["complete"] = connector.RecordRefused
	held := configure(t, s, otherKey, nil).Recovery
	delete(f.answers, "complete")
	want(t, configure(t, s, otherKey, &Setup{}), connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
	stale := *held
	stale.Revision++
	want(t, configure(t, s, otherKey, &Setup{Recovery: &stale}), connector.RecordRefused, "CONNECTOR_RECOVERY_STALE")
	want(t, configure(t, s, otherKey, &Setup{Recovery: held}), connector.RecordDone, "")
	want(t, configure(t, s, otherKey, &Setup{Recovery: held}), connector.RecordRefused, "CONNECTOR_RECOVERY_STALE")
}

func TestANewKeySettlesTheFenceOfALostChange(t *testing.T) {
	die := func() { panic("killed") }
	for name, cut := range map[string]func(*testing.T, *Capability, *fake){
		"killed before the key was stored": func(t *testing.T, s *Capability, f *fake) { f.beforeStore = die; killed(t, s) },
		"killed after the key was stored":  func(t *testing.T, s *Capability, f *fake) { f.afterStore = die; killed(t, s) },
		"the key file is not known": func(t *testing.T, s *Capability, f *fake) {
			f.storeErr = errors.New("rename")
			configure(t, s, otherKey, nil)
		},
		"the settlement was not written": func(t *testing.T, s *Capability, f *fake) {
			f.answers["complete"] = connector.RecordUnknown
			configure(t, s, otherKey, nil)
		},
		"the release was not written": func(t *testing.T, s *Capability, f *fake) {
			f.storeErr, f.answers["release"] = repoport.CredentialKept, connector.RecordUnknown
			configure(t, s, otherKey, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := composed(t)
			cut(t, s, f)
			if !fenced(f) {
				t.Fatal("no fence was left")
			}
			f.beforeStore, f.afterStore, f.storeErr, f.answers, f.calls = nil, nil, nil, map[string]connector.RecordStatus{}, nil
			generation := f.document.Count("connectors.secureMcp.generation")
			later := serve(f)
			// Without the fence's name nothing is taken over, as before.
			want(t, configure(t, later, newKey, nil), connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
			want(t, configure(t, later, newKey, &Setup{}), connector.RecordRefused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
			out := configure(t, later, newKey, standing(f))
			want(t, out, connector.RecordDone, "")
			if !slices.Equal(f.calls, []string{"store", "digest", "complete"}) || f.key != newKey || fenced(f) || out.Recovery != nil ||
				f.document.Count("connectors.secureMcp.generation") != generation || f.document.Text("connectors.secureMcp.credential") != "stored" {
				t.Fatal(f.calls, fenced(f), out.Recovery)
			}
			if strings.Contains(fmt.Sprintf("%+v", out), "fixture-runtime") {
				t.Fatal("the answer holds the key")
			}
			// An ordinary change is possible again.
			want(t, configure(t, later, firstKey, nil), connector.RecordDone, "")
		})
	}
}

func TestAStandingFenceStaysWhereAnythingElseIsUnknown(t *testing.T) {
	set := func(path string, value any) func(*fake, *capabilityport.ChangeParams) {
		return func(f *fake, _ *capabilityport.ChangeParams) { f.document = f.document.With(path, value) }
	}
	record := func(text string) *document.Object {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		object, _ := value.(*document.Object)
		return object
	}
	running := `{"state":"%s","runtimeGeneration":"` + runtimeID + `","computerGeneration":3,"buildId":"` + build + `","connectorGeneration":3,"observedAt":"t"}`
	for name, c := range map[string]struct {
		change func(*fake, *capabilityport.ChangeParams)
		code   string
	}{
		"no key":                 {func(_ *fake, c *capabilityport.ChangeParams) { c.Key = nil }, "CONNECTOR_RECOVERY_STALE"},
		"another generation":     {func(_ *fake, c *capabilityport.ChangeParams) { c.Recovery.Generation++ }, "CONNECTOR_RECOVERY_STALE"},
		"another revision":       {func(_ *fake, c *capabilityport.ChangeParams) { c.Recovery.Revision-- }, "CONNECTOR_RECOVERY_STALE"},
		"a key nobody holds":     {func(_ *fake, c *capabilityport.ChangeParams) { c.Recovery.TunnelID = &c.TunnelID }, "CONNECTOR_RECOVERY_STALE"},
		"a saved runtime":        {set("connectors.secureMcp.runtime", record(fmt.Sprintf(running, "ready"))), "CONNECTOR_RECOVERY_STALE"},
		"an unknown runtime":     {set("connectors.secureMcp.runtime", record(fmt.Sprintf(running, "outcome_unknown"))), "CONNECTOR_RECOVERY_STALE"},
		"a running client":       {func(f *fake, _ *capabilityport.ChangeParams) { f.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"an unresolved start":    {func(f *fake, _ *capabilityport.ChangeParams) { f.unresolved = true }, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"a client that was left": {func(f *fake, _ *capabilityport.ChangeParams) { f.left = true }, "CONNECTOR_ALREADY_RUNNING"},
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			key := connector.NewSecret(newKey)
			command := asked(tunnel, &key, standing(f))
			c.change(f, &command)
			before := f.document
			out := serve(f).Change(context.Background(), command)
			want(t, out, connector.RecordRefused, c.code)
			if len(f.calls) != 0 || f.document != before || f.key != firstKey {
				t.Fatal("something was written", f.calls)
			}
		})
	}
}

// Whatever does not prove the new key saved leaves the fence, and the owner may
// enter a key again.
func TestAnUnprovenKeyKeepsTheStandingFence(t *testing.T) {
	for name, c := range map[string]struct {
		script func(*fake)
		status connector.RecordStatus
		code   string
		calls  []string
	}{
		"kept":         {func(f *fake) { f.storeErr = fmt.Errorf("%w: disk full", repoport.CredentialKept) }, connector.RecordRefused, "CONNECTOR_CREDENTIAL_STORE_FAILED", []string{"store"}},
		"not known":    {func(f *fake) { f.storeErr = errors.New("sync") }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store"}},
		"another key":  {func(f *fake) { f.afterStore = func() { f.key = otherKey } }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
		"none":         {func(f *fake) { f.afterStore = func() { f.stored = false } }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
		"not readable": {func(f *fake) { f.statusErr = errors.New("unsafe") }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			c.script(f)
			later := serve(f)
			out := configure(t, later, newKey, standing(f))
			want(t, out, c.status, c.code)
			if !slices.Equal(f.calls, c.calls) || !fenced(f) || out.Recovery != nil {
				t.Fatal(f.calls, fenced(f), out.Recovery)
			}
			f.storeErr, f.statusErr, f.afterStore = nil, nil, nil
			want(t, configure(t, later, newKey, standing(f)), connector.RecordDone, "")
		})
	}
}

// Once the new key is known to be saved only its settlement is repeated.
func TestAnAdoptedFenceIsSettledByTheSameKey(t *testing.T) {
	f := lost(t)
	f.answers["complete"] = connector.RecordRefused
	later := serve(f)
	out := configure(t, later, newKey, standing(f))
	want(t, out, connector.RecordUnknown, "SETTINGS_WRITE_FAILED")
	if out.Recovery == nil || *out.Recovery.TunnelID != tunnel {
		t.Fatal("the settlement is retained", out.Recovery)
	}
	delete(f.answers, "complete")
	f.calls = nil
	want(t, configure(t, later, firstKey, standing(f)), connector.RecordRefused, "CONNECTOR_RECOVERY_STALE")
	want(t, configure(t, later, newKey, &Setup{Recovery: out.Recovery}), connector.RecordDone, "")
	if !slices.Equal(f.calls, []string{"digest", "complete"}) || f.key != newKey {
		t.Fatal(f.calls)
	}
}

// The question for a client left behind takes seconds. Settings that moved on
// meanwhile are not this key's to settle, and nothing is written.
func TestAFenceThatMovedWhileAskedIsNotTakenOver(t *testing.T) {
	for name, move := range map[string]func(*fake){
		"revision":   func(f *fake) { f.document = f.document.With("revision", f.document.Count("revision")+1) },
		"generation": func(f *fake) { f.document = f.document.With("connectors.secureMcp.generation", uint64(9)) },
		"settled":    func(f *fake) { f.document = f.document.With("setup.connect.outcomeUnknown", false) },
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			f.onAbsent = func() { move(f) }
			want(t, configure(t, serve(f), newKey, standing(f)), connector.RecordRefused, "CONNECTOR_RECOVERY_STALE")
			if len(f.calls) != 0 || f.key != firstKey {
				t.Fatal("something was written", f.calls)
			}
		})
	}
}

// unsettled is an owner that retains the settlement of otherKey.
func unsettled(t *testing.T) (*Capability, *fake, *Setup) {
	t.Helper()
	s, f := composed(t)
	f.answers["complete"] = connector.RecordRefused
	held := configure(t, s, otherKey, nil).Recovery
	if held == nil || held.TunnelID == nil || !fenced(f) {
		t.Fatal("the settlement is retained", held)
	}
	delete(f.answers, "complete")
	f.calls = nil
	return s, f, &Setup{Recovery: held}
}

// The owner is not bound to the key whose settlement failed: another one, for
// this tunnel or the next, takes the same fence over with the same proof.
func TestAnotherKeyReplacesTheRetainedOne(t *testing.T) {
	stored := []string{"store", "digest", "complete"}
	for name, c := range map[string]struct {
		tunnel string
		key    string
		change func(*fake)
		calls  []string
	}{
		"another key":                    {tunnel, newKey, func(*fake) {}, stored},
		"the same key, another tunnel":   {"tunnel_other", otherKey, func(*fake) {}, stored},
		"the same key, the file changed": {tunnel, otherKey, func(f *fake) { f.key = firstKey }, append([]string{"digest"}, stored...)},
		"the same key, the file is gone": {tunnel, otherKey, func(f *fake) { f.stored = false }, append([]string{"digest"}, stored...)},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, named := unsettled(t)
			c.change(f)
			secret := connector.NewSecret(c.key)
			out := s.Change(context.Background(), asked(c.tunnel, &secret, named))
			want(t, out, connector.RecordDone, "")
			if !slices.Equal(f.calls, c.calls) || f.key != c.key || fenced(f) || out.Recovery != nil || f.document.Text("connectors.secureMcp.tunnelId") != c.tunnel {
				t.Fatal(f.calls, fenced(f), out.Recovery)
			}
		})
	}
}

// Once the file may hold another key, the retained one settles nothing more.
func TestAReplacedKeyIsNotSettledAnyMore(t *testing.T) {
	for name, c := range map[string]struct {
		script func(*fake)
		status connector.RecordStatus
		code   string
		keeps  bool
	}{
		"a client was left": {func(f *fake) { f.left = true }, connector.RecordRefused, "CONNECTOR_ALREADY_RUNNING", true},
		"the store kept it": {func(f *fake) { f.storeErr = repoport.CredentialKept }, connector.RecordRefused, "CONNECTOR_CREDENTIAL_STORE_FAILED", true},
		"the store unknown": {func(f *fake) { f.storeErr = errors.New("sync") }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", false},
		"another key there": {func(f *fake) { f.afterStore = func() { f.key = firstKey } }, connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, named := unsettled(t)
			c.script(f)
			out := configure(t, s, newKey, named)
			want(t, out, c.status, c.code)
			if (out.Recovery != nil) != c.keeps || !fenced(f) {
				t.Fatal(out.Recovery, fenced(f))
			}
			f.left, f.storeErr, f.afterStore, f.calls = false, nil, nil, nil
			again := configure(t, s, otherKey, named)
			if c.keeps {
				want(t, again, connector.RecordDone, "")
				if !slices.Equal(f.calls, []string{"digest", "complete"}) {
					t.Fatal(f.calls)
				}
				return
			}
			want(t, again, connector.RecordRefused, "CONNECTOR_RECOVERY_STALE")
			want(t, configure(t, s, newKey, standing(f)), connector.RecordDone, "")
		})
	}
}

func TestTwoKeysForOneFenceAreOneChange(t *testing.T) {
	f := lost(t)
	later, named := serve(f), standing(f)
	keys, codes := []string{newKey, firstKey}, make([]string, 2)
	binding := connector.KeyBinding{
		Revision:   f.document.Count("revision"),
		ComputerID: f.document.Text("computer.computerId"),
	}
	var both sync.WaitGroup
	for i, key := range keys {
		both.Go(func() {
			secret := connector.NewSecret(key)
			// The caller holds the reservation: only the owner's own gate is left.
			out := later.Configure(context.Background(), capabilityport.KeyChange{
				TunnelID: tunnel,
				Key:      &secret,
				Binding:  binding,
				Recovery: named.Recovery,
			})
			codes[i] = out.Code
		})
	}
	both.Wait()
	won := slices.Index(codes, "")
	if won < 0 || codes[1-won] != "CONNECTOR_RECOVERY_STALE" || f.key != keys[won] || fenced(f) {
		t.Fatal(codes, fenced(f))
	}
}
