package admission

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestEncodeIsOneLineWithoutANewline(t *testing.T) {
	intent := strings.Repeat("a", 64)
	if got := string(encode(intent)); got != `{"schema":1,"intentSha256":"`+intent+`"}` {
		t.Fatalf("%q", got)
	}
}

func TestNamedAcceptsOnlyRecordNames(t *testing.T) {
	key := strings.Repeat("0f", 32)
	for name, want := range map[string]bool{
		key + ".json": true, key: false, key + ".JSON": false, key + ".json.tmp": false,
		strings.ToUpper(key) + ".json": false, key[1:] + ".json": false, "a" + key + ".json": false,
		"notes.txt": false, ".json": false,
	} {
		if named(name) != want {
			t.Error(name, !want)
		}
	}
}

type reading struct {
	content string
	want    repo.TurnAdmission
}

// The cases the shared fixture does not state. Each answer is what the
// TypeScript reader (JSON.parse over the bytes decoded as UTF-8) gives.
func unstated(intent string) map[string]reading {
	other := strings.Repeat("b", 64)
	record := func(schema, stored string) string {
		return `{"schema":` + schema + `,"intentSha256":"` + stored + `"}`
	}
	with := func(extra string) string {
		return `{"schema":1,"intentSha256":"` + intent + `",` + extra + `}`
	}
	return map[string]reading{
		"schema key in another case":   {`{"Schema":1,"intentSha256":"` + intent + `"}`, repo.TurnUnknown},
		"digest key in another case":   {`{"schema":1,"IntentSha256":"` + intent + `"}`, repo.TurnUnknown},
		"another case cannot override": {with(`"SCHEMA":2,"intentsha256":"` + other + `"`), repo.TurnReplayed},
		"the last schema wins":         {with(`"schema":2`), repo.TurnUnknown},
		"the last digest wins":         {with(`"intentSha256":"` + other + `"`), repo.TurnConflict},
		"an earlier value is dropped":  {`{"schema":2,"schema":1,"intentSha256":7,"intentSha256":"` + intent + `"}`, repo.TurnReplayed},
		"an escaped key":               {`{"\u0073chema":1,"intentSha256":"` + intent + `"}`, repo.TurnReplayed},
		"schema 1.0":                   {record("1.0", intent), repo.TurnReplayed},
		"schema 10e-1":                 {record("10e-1", intent), repo.TurnReplayed},
		"schema true":                  {record("true", intent), repo.TurnUnknown},
		"schema null":                  {record("null", intent), repo.TurnUnknown},
		"schema out of float range":    {record("1e400", intent), repo.TurnUnknown},
		"a huge number elsewhere":      {with(`"x":1e400`), repo.TurnReplayed},
		"a null digest":                {`{"schema":1,"intentSha256":null}`, repo.TurnUnknown},
		"invalid UTF-8 elsewhere":      {with("\"x\":\"\xff\""), repo.TurnReplayed},
		"invalid UTF-8 in the digest":  {record("1", intent[1:]+"\xff"), repo.TurnConflict},
		"invalid UTF-8 between tokens": {record("1", intent) + "\xff", repo.TurnUnknown},
		"a lone surrogate":             {record("1", `\ud800`), repo.TurnConflict},
		"a form feed":                  {"\f" + record("1", intent), repo.TurnUnknown},
		"a second value":               {record("1", intent) + "{}", repo.TurnUnknown},
		"a raw control character":      {with("\"x\":\"\x01\""), repo.TurnUnknown},
		"a string":                     {`"` + intent + `"`, repo.TurnUnknown},
	}
}

func TestClassifyReadsAsJSONParseDoes(t *testing.T) {
	intent := strings.Repeat("a", 64)
	for name, c := range unstated(intent) {
		if got := classify([]byte(c.content), intent); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}
