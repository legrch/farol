package custody

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func recovery(t *testing.T, s *Service) *Recovery {
	t.Helper()
	out, err := s.Recovery(context.Background(), RecoveryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Recovery
}

func TestARetainedReleaseLastsWhileTheDocumentStaysFenced(t *testing.T) {
	s, f := service(t)
	f.storeErr, f.answers["release"] = errors.Join(repo.CredentialKept), capability.RecordUnknown
	configure(t, s, otherKey, nil)
	held := recovery(t, s)
	if held == nil || held.TunnelID != nil || held.Generation != 3 || held.Revision != 8 {
		t.Fatal(held)
	}
	fenced := f.document
	for label, moved := range map[string]func(){
		"revision":   func() { f.document = fenced.With("revision", uint64(9)) },
		"generation": func() { f.document = fenced.With("connectors.secureMcp.generation", uint64(4)) },
		"released":   func() { f.document = fenced.With("setup.connect.outcomeUnknown", false) },
		"unshown":    func() { f.document = nil },
	} {
		s.retain(&retained{generation: 3, revision: 8})
		f.document = fenced
		if recovery(t, s) == nil {
			t.Fatal(label, "was dropped early")
		}
		moved()
		if recovery(t, s) != nil {
			t.Fatal(label, "kept")
		}
		f.document = fenced
		if recovery(t, s) != nil {
			t.Fatal(label, "came back")
		}
	}
}

func TestASourceThatMovedOnDropsTheSettlement(t *testing.T) {
	s, f := service(t)
	f.answers["complete"], f.sourceChanged = capability.RecordRefused, true
	if out := configure(t, s, otherKey, nil); out.Recovery != nil || out.Status != Unknown {
		t.Fatal(out.Status, out.Recovery)
	}
}

func TestRecoveryAnswersWhileAKeyChangeIsUnderWay(t *testing.T) {
	s, f := service(t)
	f.beforeStore = func() {
		if recovery(t, s) != nil {
			t.Error("nothing is retained yet")
		}
	}
	configure(t, s, otherKey, nil)
}

// newKey is what the owner enters after the change that left the fence.
const newKey = "fixture-runtime-key-new-00000000"

// standing names the fence the document shows, as the window does.
func standing(f *fake) *Setup {
	return &Setup{Recovery: &Recovery{Generation: f.document.Count("connectors.secureMcp.generation"), Revision: f.document.Count("revision")}}
}

func fenced(f *fake) bool { return f.document.Flag("setup.connect.outcomeUnknown") }

// killed runs a key change whose process ends where hook panics.
func killed(t *testing.T, s *Service) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("the change was not cut off")
		}
	}()
	configure(t, s, otherKey, nil)
}

// lost is a key change of a process that is gone: the document stands fenced
// and nobody retains anything.
func lost(t *testing.T) *fake {
	t.Helper()
	s, f := service(t)
	f.storeErr = errors.New("rename")
	want(t, configure(t, s, otherKey, nil).Outcome, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN")
	f.storeErr, f.calls = nil, nil
	return f
}

func TestANewKeySettlesTheFenceOfALostChange(t *testing.T) {
	die := func() { panic("killed") }
	for name, cut := range map[string]func(*testing.T, *Service, *fake){
		"killed before the key was stored": func(t *testing.T, s *Service, f *fake) { f.beforeStore = die; killed(t, s) },
		"killed after the key was stored":  func(t *testing.T, s *Service, f *fake) { f.afterStore = die; killed(t, s) },
		"the key file is not known": func(t *testing.T, s *Service, f *fake) {
			f.storeErr = errors.New("rename")
			configure(t, s, otherKey, nil)
		},
		"the settlement was not written": func(t *testing.T, s *Service, f *fake) {
			f.answers["complete"] = capability.RecordUnknown
			configure(t, s, otherKey, nil)
		},
		"the release was not written": func(t *testing.T, s *Service, f *fake) {
			f.storeErr, f.answers["release"] = repo.CredentialKept, capability.RecordUnknown
			configure(t, s, otherKey, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			cut(t, s, f)
			if !fenced(f) {
				t.Fatal("no fence was left")
			}
			f.beforeStore, f.afterStore, f.storeErr, f.answers, f.calls = nil, nil, nil, map[string]capability.RecordStatus{}, nil
			generation := f.document.Count("connectors.secureMcp.generation")
			later := serve(f)
			// Without the fence's name nothing is taken over, as before.
			want(t, configure(t, later, newKey, nil).Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
			want(t, configure(t, later, newKey, &Setup{}).Outcome, Refused, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
			out := configure(t, later, newKey, standing(f))
			want(t, out.Outcome, Done, "")
			if !slices.Equal(f.calls, []string{"store", "digest", "complete"}) || f.key != newKey || fenced(f) || out.Recovery != nil ||
				f.document.Count("connectors.secureMcp.generation") != generation || f.document.Text("connectors.secureMcp.credential") != "stored" {
				t.Fatal(f.calls, fenced(f), out.Recovery)
			}
			if strings.Contains(fmt.Sprintf("%+v", out), "fixture-runtime") {
				t.Fatal("the answer holds the key")
			}
			// An ordinary change is possible again.
			want(t, configure(t, later, firstKey, nil).Outcome, Done, "")
		})
	}
}

func TestAStandingFenceStaysWhereAnythingElseIsUnknown(t *testing.T) {
	set := func(path string, value any) func(*fake, *ConfigureCommand) {
		return func(f *fake, _ *ConfigureCommand) { f.document = f.document.With(path, value) }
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
		change func(*fake, *ConfigureCommand)
		code   string
	}{
		"no key":                 {func(_ *fake, c *ConfigureCommand) { c.Key = nil }, "CONNECTOR_RECOVERY_STALE"},
		"another generation":     {func(_ *fake, c *ConfigureCommand) { c.Setup.Recovery.Generation++ }, "CONNECTOR_RECOVERY_STALE"},
		"another revision":       {func(_ *fake, c *ConfigureCommand) { c.Setup.Recovery.Revision-- }, "CONNECTOR_RECOVERY_STALE"},
		"a key nobody holds":     {func(_ *fake, c *ConfigureCommand) { c.Setup.Recovery.TunnelID = &c.TunnelID }, "CONNECTOR_RECOVERY_STALE"},
		"a pending app check":    {set("connectors.secureMcp.appVerificationPending", true), "CONNECTOR_RECOVERY_STALE"},
		"a saved runtime":        {set("connectors.secureMcp.runtime", record(fmt.Sprintf(running, "ready"))), "CONNECTOR_RECOVERY_STALE"},
		"an unknown runtime":     {set("connectors.secureMcp.runtime", record(fmt.Sprintf(running, "outcome_unknown"))), "CONNECTOR_RECOVERY_STALE"},
		"a running client":       {func(f *fake, _ *ConfigureCommand) { f.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"an unresolved start":    {func(f *fake, _ *ConfigureCommand) { f.unresolved = true }, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"a client that was left": {func(f *fake, _ *ConfigureCommand) { f.left = true }, "CONNECTOR_ALREADY_RUNNING"},
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			key := connector.NewSecret(newKey)
			command := ConfigureCommand{TunnelID: tunnel, Key: &key, Setup: standing(f)}
			c.change(f, &command)
			before := f.document
			out, err := serve(f).Configure(context.Background(), command)
			if err != nil {
				t.Fatal(err)
			}
			want(t, out.Outcome, Refused, c.code)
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
		status Status
		code   string
		calls  []string
	}{
		"kept":         {func(f *fake) { f.storeErr = fmt.Errorf("%w: disk full", repo.CredentialKept) }, Refused, "CONNECTOR_CREDENTIAL_STORE_FAILED", []string{"store"}},
		"not known":    {func(f *fake) { f.storeErr = errors.New("sync") }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store"}},
		"another key":  {func(f *fake) { f.afterStore = func() { f.key = otherKey } }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
		"none":         {func(f *fake) { f.afterStore = func() { f.stored = false } }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
		"not readable": {func(f *fake) { f.statusErr = errors.New("unsafe") }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", []string{"store", "digest"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			c.script(f)
			later := serve(f)
			out := configure(t, later, newKey, standing(f))
			want(t, out.Outcome, c.status, c.code)
			if !slices.Equal(f.calls, c.calls) || !fenced(f) || out.Recovery != nil {
				t.Fatal(f.calls, fenced(f), out.Recovery)
			}
			f.storeErr, f.statusErr, f.afterStore = nil, nil, nil
			want(t, configure(t, later, newKey, standing(f)).Outcome, Done, "")
		})
	}
}

// Once the new key is known to be saved only its settlement is repeated.
func TestAnAdoptedFenceIsSettledByTheSameKey(t *testing.T) {
	f := lost(t)
	f.answers["complete"] = capability.RecordRefused
	later := serve(f)
	out := configure(t, later, newKey, standing(f))
	want(t, out.Outcome, Unknown, "SETTINGS_WRITE_FAILED")
	if out.Recovery == nil || *out.Recovery.TunnelID != tunnel {
		t.Fatal("the settlement is retained", out.Recovery)
	}
	delete(f.answers, "complete")
	f.calls = nil
	want(t, configure(t, later, firstKey, standing(f)).Outcome, Refused, "CONNECTOR_RECOVERY_STALE")
	want(t, configure(t, later, newKey, &Setup{Recovery: out.Recovery}).Outcome, Done, "")
	if !slices.Equal(f.calls, []string{"digest", "complete"}) || f.key != newKey {
		t.Fatal(f.calls)
	}
}

// The question for a client left behind takes seconds. Settings that moved on
// meanwhile are not this key's to settle, and nothing is written.
func TestAFenceThatMovedWhileAskedIsNotTakenOver(t *testing.T) {
	for name, move := range map[string]func(*fake){
		"revision":     func(f *fake) { f.document = f.document.With("revision", f.document.Count("revision")+1) },
		"generation":   func(f *fake) { f.document = f.document.With("connectors.secureMcp.generation", uint64(9)) },
		"an app check": func(f *fake) { f.document = f.document.With("connectors.secureMcp.appVerificationPending", true) },
		"settled":      func(f *fake) { f.document = f.document.With("setup.connect.outcomeUnknown", false) },
	} {
		t.Run(name, func(t *testing.T) {
			f := lost(t)
			f.onAbsent = func() { move(f) }
			want(t, configure(t, serve(f), newKey, standing(f)).Outcome, Refused, "CONNECTOR_RECOVERY_STALE")
			if len(f.calls) != 0 || f.key != firstKey {
				t.Fatal("something was written", f.calls)
			}
		})
	}
}

// unsettled is an owner that retains the settlement of otherKey.
func unsettled(t *testing.T) (*Service, *fake, *Setup) {
	t.Helper()
	s, f := service(t)
	f.answers["complete"] = capability.RecordRefused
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
		tunnel, key string
		change      func(*fake)
		calls       []string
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
			out, err := s.Configure(context.Background(), ConfigureCommand{TunnelID: c.tunnel, Key: &secret, Setup: named})
			if err != nil {
				t.Fatal(err)
			}
			want(t, out.Outcome, Done, "")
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
		status Status
		code   string
		keeps  bool
	}{
		"a client was left": {func(f *fake) { f.left = true }, Refused, "CONNECTOR_ALREADY_RUNNING", true},
		"the store kept it": {func(f *fake) { f.storeErr = repo.CredentialKept }, Refused, "CONNECTOR_CREDENTIAL_STORE_FAILED", true},
		"the store unknown": {func(f *fake) { f.storeErr = errors.New("sync") }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", false},
		"another key there": {func(f *fake) { f.afterStore = func() { f.key = firstKey } }, Unknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, named := unsettled(t)
			c.script(f)
			out := configure(t, s, newKey, named)
			want(t, out.Outcome, c.status, c.code)
			if (out.Recovery != nil) != c.keeps || !fenced(f) {
				t.Fatal(out.Recovery, fenced(f))
			}
			f.left, f.storeErr, f.afterStore, f.calls = false, nil, nil, nil
			again := configure(t, s, otherKey, named)
			if c.keeps {
				want(t, again.Outcome, Done, "")
				if !slices.Equal(f.calls, []string{"digest", "complete"}) {
					t.Fatal(f.calls)
				}
				return
			}
			want(t, again.Outcome, Refused, "CONNECTOR_RECOVERY_STALE")
			want(t, configure(t, s, newKey, standing(f)).Outcome, Done, "")
		})
	}
}

func TestTwoKeysForOneFenceAreOneChange(t *testing.T) {
	f := lost(t)
	later, named := serve(f), standing(f)
	keys, codes := []string{newKey, firstKey}, make([]string, 2)
	var both sync.WaitGroup
	for i, key := range keys {
		both.Go(func() {
			secret := connector.NewSecret(key)
			// The caller holds the reservation: only the owner's own gate is left.
			out, err := later.Configure(context.Background(), ConfigureCommand{TunnelID: tunnel, Key: &secret, Setup: named, Held: true})
			if err == nil {
				codes[i] = out.Code
			}
		})
	}
	both.Wait()
	won := slices.Index(codes, "")
	if won < 0 || codes[1-won] != "CONNECTOR_RECOVERY_STALE" || f.key != keys[won] || fenced(f) {
		t.Fatal(codes, fenced(f))
	}
}
