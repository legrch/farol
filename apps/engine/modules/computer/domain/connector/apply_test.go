package connector

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestApplyAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "apply", func(settings Settings, input struct {
		Next   settingsRow `json:"next"`
		Proven bool        `json:"provenPending"`
	}) (Delta, error) {
		return Apply(settings, input.Next.value(), input.Proven)
	})
}

// No rule may settle an unknown process: over every row that starts with one,
// the saved runtime stays and the unknown flag is not cleared.
func TestNoRuleSettlesAnUnknownProcess(t *testing.T) {
	covered := 0
	for _, row := range recordRows(t) {
		if !row.Settings.value().Connector.runtimeUnknown() {
			continue
		}
		covered++
		answer := row.Answer.(map[string]any)
		delta, changed := answer["delta"].(map[string]any)
		if !changed {
			continue
		}
		if connector, ok := delta["connector"].(map[string]any); ok {
			if _, moved := connector["runtime"]; moved {
				t.Errorf("%s moves an unknown runtime", row.Name)
			}
		}
		if connect, ok := delta["connect"].(map[string]any); ok &&
			row.Settings.Connect.OutcomeUnknown && connect["outcomeUnknown"] != true {
			t.Errorf("%s clears the unknown flag", row.Name)
		}
	}
	if covered < 15 {
		t.Fatalf("only %d rows start unknown", covered)
	}
}

// writers calls every exported rule that answers a change, with the input it is
// most likely to admit over these settings.
var writers = map[string]func(Settings) []func() (Delta, error){
	"Apply": func(s Settings) []func() (Delta, error) {
		next := s
		next.Revision++
		next.Connector = withdrawn(s.Connector)
		next.Connect.OutcomeUnknown = false
		return []func() (Delta, error){
			func() (Delta, error) { return Apply(s, s, true) },
			func() (Delta, error) { return Apply(s, next, true) },
		}
	},
	"SelectClient": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return SelectClient(s, ClientSelection{Version: "2"}, recordNow) })
	},
	"SelectTunnel": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return SelectTunnel(s, "tunnel-2") })
	},
	"RecordCredential": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return RecordCredential(s, CredentialMissing) })
	},
	"BeginCredential": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return BeginCredential(s) })
	},
	"CompleteCredential": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return CompleteCredential(s, "tunnel-2", s.Connector.Generation, &s.Revision)
		})
	},
	"ReleaseCredential": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return ReleaseCredential(s, s.Connector.Generation, s.Revision) })
	},
	"SelectApp": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return SelectApp(s, AppSelection{
				Name:                "other",
				TunnelID:            *s.Connector.TunnelID,
				ConnectorGeneration: s.Connector.Generation,
			})
		})
	},
	"ObserveRuntime": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return ObserveRuntime(s, RuntimeObservation{
				State:              RuntimeReady,
				RuntimeGeneration:  "next",
				ComputerGeneration: s.Computer.Generation,
			}, recordNow)
		})
	},
	"PublishStop": func(s Settings) []func() (Delta, error) {
		return []func() (Delta, error){
			func() (Delta, error) { return PublishStop(s, Stop{Purpose: StopRequested}, recordNow) },
			func() (Delta, error) { return PublishStop(s, Stop{Purpose: StopForVerification}, recordNow) },
			func() (Delta, error) {
				return PublishStop(s, Stop{
					Purpose: StopRequested,
					Refusal: domain.ErrConnectorClientStale,
				}, recordNow)
			},
		}
	},
	"Confirm": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return Confirm(s, recordNow) })
	},
}

func one(call func() (Delta, error)) []func() (Delta, error) { return []func() (Delta, error){call} }

// unknownProcesses is an unknown runtime under each thing that could make a
// rule treat it as stale or settled.
func unknownProcesses() []Settings {
	tunnel := "tunnel-1"
	var states []Settings
	for _, flag := range []bool{false, true} {
		for _, confirmation := range []*Confirmation{nil, {TunnelID: tunnel, ConnectorGeneration: 2}} {
			for _, computer := range []uint64{1, 2} {
				for _, generation := range []uint64{2, 3} {
					states = append(states, Settings{
						Revision: 5,
						Computer: Computer{Generation: computer},
						Connector: Connector{
							Generation:   generation,
							TunnelID:     &tunnel,
							TunnelClient: &TunnelClient{},
							Credential:   CredentialStored,
							Confirmation: confirmation,
							Runtime: &Runtime{
								RuntimeObservation: RuntimeObservation{
									State:              RuntimeUnknown,
									RuntimeGeneration:  "runtime",
									ComputerGeneration: 1,
								},
								ConnectorGeneration: 2,
							},
						},
						Connect: Readiness{OutcomeUnknown: flag},
					})
				}
			}
		}
	}
	return states
}

// Whatever an exported rule answers over an unknown process, the process is
// still there afterwards and no start is admitted.
func TestNoExportedRuleDropsAnUnknownProcess(t *testing.T) {
	clear := StartGate{
		OriginalStopClear: true,
		Fence: &FenceRecovery{
			Status: "kept",
			Held:   true,
		},
	}
	for name, calls := range writers {
		for _, state := range unknownProcesses() {
			for _, call := range calls(state) {
				delta, err := call()
				if err != nil {
					continue
				}
				after := merged(t, state, delta)
				if !same(after.Connector.Runtime, state.Connector.Runtime) ||
					state.Connect.OutcomeUnknown && !after.Connect.OutcomeUnknown ||
					AdmitStart(after, clear) != error(domain.ErrConnectorUnknown) {
					t.Errorf("%s over computer %d, connector %d, flag %t, confirmed %t: %+v", name,
						state.Computer.Generation, state.Connector.Generation, state.Connect.OutcomeUnknown,
						state.Connector.Confirmed(), after.Connector.Runtime)
				}
			}
		}
	}
}

// The table above names every exported rule that answers a change.
func TestEveryWritingRuleIsHeldToTheUnknownProcess(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var declared, held []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			rule, ok := declaration.(*ast.FuncDecl)
			if !ok || rule.Recv != nil || !rule.Name.IsExported() || rule.Type.Results == nil {
				continue
			}
			if result, ok := rule.Type.Results.List[0].Type.(*ast.Ident); ok && result.Name == "Delta" {
				declared = append(declared, rule.Name.Name)
			}
		}
	}
	for name := range writers {
		held = append(held, name)
	}
	// Invalidate decides no write: it names the records a write left stale, an
	// unknown one too, and the publication refuses a write that would lose it
	// (ConnectorUnknown in domain/settings). Settle is the one rule that ends an
	// unknown process, on a proof only its caller has; it is held to every such
	// state by TestSettleOverEveryUnknownProcess.
	declared = slices.DeleteFunc(declared, func(name string) bool { return name == "Invalidate" || name == "Settle" })
	slices.Sort(declared)
	slices.Sort(held)
	if !slices.Equal(declared, held) {
		t.Fatalf("declared %v\nheld %v", declared, held)
	}
}

func TestDeltaWritesAClearedFieldAsNullAndOmitsTheRest(t *testing.T) {
	tunnel := "tunnel-1"
	before := Settings{
		Revision: 4,
		Connector: Connector{
			Generation: 2,
			TunnelID:   &tunnel,
		},
	}
	after := before
	after.Connector.TunnelID = nil
	delta := diff(before, after)
	cleared := delta.Connector
	if delta.Revision != nil || delta.Connect != nil || cleared == nil || cleared.TunnelID == nil || cleared.TunnelID.Value != nil {
		t.Fatalf("%+v", delta)
	}
	if *cleared != (ConnectorDelta{TunnelID: cleared.TunnelID}) {
		t.Fatalf("%+v", cleared)
	}
	if !diff(before, before).Unchanged() {
		t.Fatal("equal settings changed")
	}
	// Equal values behind different pointers are not a change.
	same := "tunnel-1"
	after.Connector.TunnelID = &same
	if !diff(before, after).Unchanged() {
		t.Fatal("an equal tunnel changed")
	}
}

func TestSameReadsValuesThroughEveryPointer(t *testing.T) {
	action, again, other := "act", "act", "b"
	readiness := func(needs *string) Readiness { return Readiness{NeedsAction: needs} }
	if !sameReadiness(readiness(&action), readiness(&again)) ||
		sameReadiness(readiness(&action), readiness(&other)) ||
		sameReadiness(readiness(&action), readiness(nil)) {
		t.Fatal("readiness is compared by value")
	}
	confirmation := func(at string) *Confirmation { return &Confirmation{ConfirmedAt: at} }
	if !same(confirmation("r"), confirmation("r")) || same(confirmation("r"), confirmation("s")) ||
		same(confirmation("r"), nil) {
		t.Fatal("a confirmation is compared by value")
	}
}

// merged is the settings with a delta written, as its consumer writes it: a
// field that is absent stays, null removes the value.
func merged(t *testing.T, settings Settings, delta Delta) Settings {
	t.Helper()
	document := generic(t, rowOf(settings)).(map[string]any)
	for key, value := range generic(t, spelled(delta)).(map[string]any) {
		if key != "connector" {
			document[key] = value
			continue
		}
		connector := document[key].(map[string]any)
		for field, changed := range value.(map[string]any) {
			connector[field] = changed
		}
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var result settingsRow
	decodeExact(t, data, &result)
	out := result.value()
	// No delta names the Computer facts.
	out.Computer = settings.Computer
	return out
}

func TestEveryRemovalIsWritten(t *testing.T) {
	text := "value"
	full := Settings{
		Revision: 3,
		Connector: Connector{
			TunnelID:     &text,
			TunnelClient: &TunnelClient{},
			ChatGPTApp:   &AppSelection{},
			Runtime:      &Runtime{},
			Confirmation: &Confirmation{},
		},
		Connect: Readiness{
			NeedsAction: &text,
			Unavailable: &text,
			Recovery:    text,
		},
	}
	for name, remove := range map[string]func(*Settings){
		"tunnel":       func(s *Settings) { s.Connector.TunnelID = nil },
		"client":       func(s *Settings) { s.Connector.TunnelClient = nil },
		"app":          func(s *Settings) { s.Connector.ChatGPTApp = nil },
		"runtime":      func(s *Settings) { s.Connector.Runtime = nil },
		"confirmation": func(s *Settings) { s.Connector.Confirmation = nil },
		"needs action": func(s *Settings) { s.Connect.NeedsAction = nil },
		"unavailable":  func(s *Settings) { s.Connect.Unavailable = nil },
		"recovery":     func(s *Settings) { s.Connect.Recovery = "" },
	} {
		after := full
		remove(&after)
		delta := diff(full, after)
		if delta.Unchanged() {
			t.Errorf("%s: a removal reads as unchanged", name)
		}
		if got := merged(t, full, delta); !reflect.DeepEqual(got, after) {
			t.Errorf("%s: written back %+v", name, got.Connector)
		}
	}
}

// The step is held to the desktop's on its own; Apply's rows hold the guard.
func TestInvalidateAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "invalidate", func(settings Settings, _ none) (Delta, error) {
		return diff(settings, invalidate(settings)), nil
	})
}

func TestInvalidateNamesOnlyWhatIsStale(t *testing.T) {
	settings := Settings{
		Revision:  4,
		Connector: Connector{Generation: 2},
		Computer:  Computer{Generation: 1},
	}
	if !Invalidate(settings).Unchanged() {
		t.Fatal("nothing is stale")
	}
	settings.Connector.Runtime = &Runtime{ConnectorGeneration: 1}
	delta := Invalidate(settings)
	if delta.Revision != nil || delta.Connector == nil || *delta.Connector.Generation != 3 || delta.Connector.Runtime == nil || delta.Connect == nil {
		t.Fatalf("%+v", delta)
	}
	if got := Pending(settings); got.NeedsAction == nil || *got.NeedsAction != "Choose the verified tunnel-client executable." {
		t.Fatalf("%+v", got)
	}
}
