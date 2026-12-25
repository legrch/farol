package connector

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestApplyAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "apply", func(settings Settings, input struct {
		Next          Settings `json:"next"`
		ProvenPending bool     `json:"provenPending"`
	}) (Delta, error) {
		return Apply(settings, input.Next, input.ProvenPending)
	})
}

// No rule may settle an unknown process: over every row that starts with one,
// the saved runtime stays and the unknown flag is not cleared.
func TestNoRuleSettlesAnUnknownProcess(t *testing.T) {
	covered := 0
	for _, row := range recordRows(t) {
		if !row.Settings.Connector.runtimeUnknown() {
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
				Name: "other", TunnelID: *s.Connector.TunnelID, ConnectorGeneration: s.Connector.Generation,
			})
		})
	},
	"ObserveRuntime": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return ObserveRuntime(s, RuntimeObservation{
				State: RuntimeReady, RuntimeGeneration: "next", ComputerGeneration: s.Computer.Generation,
			}, recordNow)
		})
	},
	"PrepareChallenge": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return PrepareChallenge(s, ChallengeRequest{
				Challenge: "next", RuntimeGeneration: "runtime", ComputerGeneration: s.Computer.Generation,
			}, recordNow)
		})
	},
	"Attach": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return Attach(s, AttachmentProof{
				RuntimeGeneration: "runtime", ComputerGeneration: s.Computer.Generation, ChallengeSHA256: "digest",
			}, recordNow)
		})
	},
	"RecordPending": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return RecordPending(s, "runtime") })
	},
	"ClearPending": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) {
			return ClearPending(s, PendingExpectation{
				TunnelID: *s.Connector.TunnelID, ConnectorGeneration: s.Connector.Generation,
				ComputerGeneration: s.Computer.Generation, RuntimeGeneration: "runtime",
				ChallengeSHA256: "digest",
			})
		})
	},
	"PublishStop": func(s Settings) []func() (Delta, error) {
		return []func() (Delta, error){
			func() (Delta, error) { return PublishStop(s, Stop{Purpose: StopRequested}, recordNow) },
			func() (Delta, error) { return PublishStop(s, Stop{Purpose: StopForUpdate}, recordNow) },
			func() (Delta, error) {
				return PublishStop(s, Stop{Purpose: StopRequested, Refusal: RefusedClientStale}, recordNow)
			},
		}
	},
	"Capture": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return Capture(s) })
	},
	"Retain": func(s Settings) []func() (Delta, error) {
		return one(func() (Delta, error) { return Retain(s, s), nil })
	},
}

func one(call func() (Delta, error)) []func() (Delta, error) { return []func() (Delta, error){call} }

// unknownProcesses is an unknown runtime under each thing that could make a
// rule treat it as stale or settled.
func unknownProcesses() []Settings {
	tunnel, pending := "tunnel-1", true
	var states []Settings
	for _, flag := range []bool{false, true} {
		for _, marker := range []*bool{nil, &pending} {
			for _, computer := range []uint64{1, 2} {
				for _, generation := range []uint64{2, 3} {
					states = append(states, Settings{
						Revision: 5,
						Computer: Computer{Generation: computer},
						Connector: Connector{
							Generation: generation, TunnelID: &tunnel, TunnelClient: &TunnelClient{},
							Credential: CredentialStored, AppVerificationPending: marker,
							Runtime: &Runtime{
								RuntimeObservation: RuntimeObservation{
									State: RuntimeUnknown, RuntimeGeneration: "runtime", ComputerGeneration: 1,
								},
								ConnectorGeneration: 2,
							},
							Challenge: &Challenge{
								ChallengeSHA256: "digest", RuntimeGeneration: "runtime", ComputerGeneration: 1,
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
	clear := StartGate{OriginalStopClear: true, Fence: &FenceRecovery{Status: "kept", Held: true}}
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
					AdmitStart(after, clear) != error(RefusedUnknown) {
					t.Errorf("%s over computer %d, connector %d, flag %t, check %t: %+v", name,
						state.Computer.Generation, state.Connector.Generation, state.Connect.OutcomeUnknown,
						state.Connector.AppPending(), after.Connector.Runtime)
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
