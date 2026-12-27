package input_test

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

func TestDecodeProfileBinding(t *testing.T) {
	const current = `{"schema":"farol-native-profile/2","profileId":"profile","computerId":"host"}`
	const old = `{"computerId":":A.z_0\/-","profileId":"profile","schema":"farol-native-profile/1"}`
	full := current + strings.Repeat(" ", 4096-len(current))
	longest := strings.Repeat("X", 120)
	for raw, want := range map[string]string{
		old: ":A.z_0/-", current: "host", full: "host",
		strings.Replace(current, "host", longest, 1): longest,
	} {
		if id, got, err := input.DecodeProfileBinding([]byte(raw)); err != nil || id != "profile" || got != want {
			t.Fatalf("got %q of %q, %v, want %q", got, id, err, want)
		}
	}

	reject := func(raw string) {
		t.Helper()
		if id, got, err := input.DecodeProfileBinding([]byte(raw)); err == nil || id+got != "" {
			t.Fatalf("expected rejection without an ID, got %q and %q, %v", id, got, err)
		}
	}
	for _, id := range []string{"", ".profile", "a b", longest + "x"} {
		reject(strings.Replace(current, "profile\"", id+"\"", 1))
	}
	for _, id := range []string{"", "a b", "a\\b", "é", longest + "x", "\xff", `\ud800`, `a\n`} {
		reject(strings.Replace(current, "host", id, 1))
	}
	for _, raw := range []string{
		"", full + " ", "null", "[" + current + "]", current + "{}", current[:len(current)-1],
		strings.Replace(current, "/2", "/3", 1),
		strings.Replace(current, "computerId", "ComputerId", 1),
		strings.Replace(current, `"host"`, "null", 1),
		strings.Replace(current, `"profileId":"profile",`, "", 1),
		strings.Replace(current, "{", `{"extra":true,`, 1),
		strings.Replace(current, "{", `{"schema":"farol-native-profile/1",`, 1),
		strings.Replace(current, "{", `{"computer\u0049d":"other",`, 1),
	} {
		reject(raw)
	}
}
