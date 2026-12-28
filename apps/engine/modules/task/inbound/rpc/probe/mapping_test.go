package probe

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// same compares two bodies as values and holds the first to the wire's shape.
func same(t *testing.T, got []byte, want string) {
	t.Helper()
	if err := wire.Validate("TaskCodexProbeResponse", got); err != nil {
		t.Fatal(err, string(got))
	}
	var one, other any
	if json.Unmarshal(got, &one) != nil || json.Unmarshal([]byte(want), &other) != nil || !reflect.DeepEqual(one, other) {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func digest(letter string) string { return strings.Repeat(letter, 64) }

func found() codex.Probed {
	over := func(base, letter string) codex.Witness {
		return codex.Witness{BaseSchemaSHA256: digest(base), SchemaSHA256: digest(letter)}
	}
	return codex.Probed{Path: "/codex", SHA256: digest("a"), Version: "1.2.3", Protocol: codex.Protocol, SchemaSHA256: digest("b"),
		Handoff: over("b", "c"), Followup: over("c", "d"), Message: over("c", "e"), Interrupt: over("c", "f")}
}

// The desktop reads the same answers in apps/desktop/bridge/task/probe.test.ts.
func TestCheckedSpellsTheAnswersThatTheDesktopReads(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/codex-probe-answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var answers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &answers); err != nil {
		t.Fatal(err)
	}
	lacking, moved := found(), found()
	lacking.Followup = codex.Witness{Code: codex.FollowupLacking}
	lacking.Message, lacking.Interrupt = codex.Witness{Code: codex.MessageLacking}, codex.Witness{Code: codex.SchemaUnsafe}
	moved.Handoff = codex.Witness{Code: codex.TaskSourceChanged}
	cases := map[string]codex.Probed{"everything proven": found(), "a control lacking and one not read": lacking, "files that moved": moved}
	if len(cases) != len(answers) {
		t.Fatalf("%d answers", len(answers))
	}
	for name, probed := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := checked(probed.Joined())
			if err != nil {
				t.Fatal(err)
			}
			spelled, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(answer)
			if err != nil {
				t.Fatal(err)
			}
			same(t, spelled, string(answers[name]))
		})
	}
}

func TestCheckedCarriesNoPathThatIsNotText(t *testing.T) {
	probed := found()
	probed.Path = "/\xff"
	if answer, err := checked(probed); answer != nil || err != errText {
		t.Fatal(answer, err)
	}
}
