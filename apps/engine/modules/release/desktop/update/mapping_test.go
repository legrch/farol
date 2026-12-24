package update

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Every kind the rules hand out fits the closed effect and carries the arguments
// of its kind only.
func TestEveryEffectKindCarriesOnlyItsArguments(t *testing.T) {
	pkg := rules.Package{Handle: "stage-a", Version: "2.0.0", BuildID: buildA, ArchiveSHA256: digest, ArtifactSHA256: digest, Notes: "notes"}
	full := rules.Effect{
		ID: 1 << 60, View: rules.View{Phase: rules.Idle}, Package: pkg, BuildID: buildA, Action: rules.Rollback, Key: "key",
		Versioned: true, Version: "2.0.0", Reuse: true, Enabled: true, Scope: "download-and-install", Confirmed: "2.0.0", DeadlineAt: 5,
	}
	arguments := map[rules.EffectKind][]string{
		rules.Publish: {"view"}, rules.CancelPending: {}, rules.RecoverRetained: {}, rules.Discover: {}, rules.Transfer: {},
		rules.Import: {}, rules.Retain: {"package"}, rules.SkipBuild: {"buildId"}, rules.DeferBuild: {"buildId"},
		rules.Apply: {"package", "confirmedVersion"}, rules.ApplyQuitting: {"package", "deadlineAt"},
		rules.RestorePrevious: {"action"}, rules.DescribeNotice: {"view", "version", "reuse"}, rules.MarkSeen: {"key"},
		rules.ResolveFailure: {}, rules.ReadAutomatic: {}, rules.WriteAutomatic: {"enabled", "scope"},
		rules.ReadQuitPreference: {}, rules.WriteQuitPreference: {"enabled"},
	}
	// The nineteen kinds of the schema's closed list.
	if len(arguments) != 19 {
		t.Fatal("kinds", len(arguments))
	}
	for _, kind := range slices.Sorted(maps.Keys(arguments)) {
		effect := full
		effect.Kind = kind
		raw, err := json.Marshal(outgoing(effect))
		if err != nil || wire.Validate("ReleaseUpdateEffect", raw) != nil {
			t.Fatal(kind, err, string(raw))
		}
		var fields map[string]any
		if json.Unmarshal(raw, &fields) != nil || fields["effect"] != "1152921504606846976" || fields["kind"] != string(kind) {
			t.Fatal(kind, string(raw))
		}
		for name := range fields {
			if name != "effect" && name != "kind" && !slices.Contains(arguments[kind], name) {
				t.Error(kind, "carries", name)
			}
		}
		if len(fields) != len(arguments[kind])+2 {
			t.Error(kind, "misses one of", arguments[kind], string(raw))
		}
	}
	if sent := outgoing(rules.Effect{Kind: rules.Publish, View: rules.View{Phase: rules.Idle}}); sent.Effect != nil {
		t.Error("a notification asks for an answer")
	}
}

func TestEveryPortIsCarried(t *testing.T) {
	all := ports(wire.ReleaseUpdatePorts{
		ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true, Notice: true,
		NoticeSeen: true, FailureResolved: true, PrepareLocal: true, ApplyOnQuit: true,
	})
	if all != (rules.Ports{
		ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true, Notice: true,
		NoticeSeen: true, FailureResolved: true, PrepareLocal: true, ApplyOnQuit: true,
	}) {
		t.Fatal(all)
	}
}

// The quit state has a deadline once one began and a receipt once it settled.
func TestAQuitStateShowsWhatItHas(t *testing.T) {
	receipt := rules.Receipt{Status: rules.ReceiptAccepted}
	for status, want := range map[rules.QuitStatus]string{
		rules.QuitIdle:    `{"status":"idle"}`,
		rules.QuitPending: `{"status":"pending","deadlineAt":"9"}`,
		rules.QuitSettled: `{"status":"settled","deadlineAt":"9","receipt":{"status":"accepted"}}`,
	} {
		raw, err := json.Marshal(quitState(rules.QuitState{Status: status, DeadlineAt: 9, Receipt: receipt}))
		if err != nil || string(raw) != want {
			t.Error(status, string(raw), err)
		}
	}
}
