package launch

import (
	"strings"
	"testing"
)

func TestDecodeTakesOneExactPairFromANativeBackend(t *testing.T) {
	var host, temp Flag
	if selected, err := Decode(host, temp, false); selected != nil || err != nil {
		t.Fatal("absent pair", selected, err)
	}
	if err := host.Set("codex"); err != nil || host.String() != "codex" || host.Count != 1 {
		t.Fatal(host, err)
	}
	if err := temp.Set("/app/tmp"); err != nil {
		t.Fatal(err)
	}
	if selected, err := Decode(host, temp, true); err != nil || selected == nil || *selected != (Read{HostID: "codex", TrustedTemp: "/app/tmp", Handoff: HandoffRights{See: true, Create: true}, JournalOnly: true}) {
		t.Fatal("exact pair", selected, err)
	}
	twice := host
	_ = twice.Set("codex")
	for name, c := range map[string]struct {
		host, temp Flag
		native     bool
	}{
		"nonnative":      {host, temp, false},
		"host-only":      {host, Flag{}, true},
		"temp-only":      {Flag{}, temp, true},
		"duplicate-host": {twice, temp, true},
		"duplicate-temp": {host, Flag{Value: "/app/tmp", Count: 2}, true},
		"empty-pair":     {Flag{Count: 1}, Flag{Count: 1}, true},
	} {
		if selected, err := Decode(c.host, c.temp, c.native); selected != nil || err == nil || err.Error() != "CODEX_READ_LAUNCH_INVALID" {
			t.Fatal(name, selected, err)
		}
	}
}

func TestDecodeRefusesOtherHostsAndUncanonicalParents(t *testing.T) {
	for _, host := range []string{"", "other", "Codex", "codex/other"} {
		if selected, err := Decode(Flag{Value: host, Count: 1}, Flag{Value: "/app/tmp", Count: 1}, true); err == nil || selected != nil {
			t.Fatal("invalid host accepted", host)
		}
	}
	for _, path := range []string{"", "/", "relative", "/app/../tmp", "/app/tmp/", "/app//tmp", "/app/\x00tmp", "/app/\ntmp", "/app/\x7ftmp", "/" + strings.Repeat("x", 256), "/" + strings.Repeat("a/", 2048) + "z", "/app/\xff"} {
		if selected, err := Decode(Flag{Value: "codex", Count: 1}, Flag{Value: path, Count: 1}, true); err == nil || selected != nil {
			t.Fatal("invalid canonical parent accepted")
		}
	}
}

func TestReadComposesOnlyASelection(t *testing.T) {
	var composed []Read
	compose := func(read Read) { composed = append(composed, read) }
	(*Read)(nil).Compose(compose)
	if composed != nil {
		t.Fatal("an absent selection composed a read", composed)
	}
	selected := Read{HostID: "codex", TrustedTemp: "/private/temp"}
	selected.Compose(compose)
	if len(composed) != 1 || composed[0] != selected {
		t.Fatal("selection lost", composed)
	}
}

func TestOrdinaryLaunchDoesNotOfferProviderHistory(t *testing.T) {
	r, err := Decode(Flag{Value: "codex", Count: 1}, Flag{Value: "/private/temp", Count: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	r.OfferTurn(func(host string) { t.Fatal(host) })
}
