package delegation

import (
	"strings"
	"testing"
)

func TestDecodeReadLaunchTakesOneExactPairFromANativeBackend(t *testing.T) {
	var host, temp LaunchFlag
	if selected, err := DecodeReadLaunch(host, temp, false); selected != nil || err != nil {
		t.Fatal("absent pair", selected, err)
	}
	if err := host.Set("codex"); err != nil || host.String() != "codex" || host.Count != 1 {
		t.Fatal(host, err)
	}
	if err := temp.Set("/app/tmp"); err != nil {
		t.Fatal(err)
	}
	if selected, err := DecodeReadLaunch(host, temp, true); err != nil || selected == nil || *selected != (ReadLaunch{HostID: "codex", TrustedTemp: "/app/tmp"}) {
		t.Fatal("exact pair", selected, err)
	}
	twice := host
	_ = twice.Set("codex")
	for name, c := range map[string]struct {
		host, temp LaunchFlag
		native     bool
	}{
		"nonnative":      {host, temp, false},
		"host-only":      {host, LaunchFlag{}, true},
		"temp-only":      {LaunchFlag{}, temp, true},
		"duplicate-host": {twice, temp, true},
		"duplicate-temp": {host, LaunchFlag{Value: "/app/tmp", Count: 2}, true},
		"empty-pair":     {LaunchFlag{Count: 1}, LaunchFlag{Count: 1}, true},
	} {
		if selected, err := DecodeReadLaunch(c.host, c.temp, c.native); selected != nil || err == nil || err.Error() != "CODEX_READ_LAUNCH_INVALID" {
			t.Fatal(name, selected, err)
		}
	}
}

func TestDecodeReadLaunchRefusesOtherHostsAndUncanonicalParents(t *testing.T) {
	for _, host := range []string{"", "other", "Codex", "codex/other"} {
		if selected, err := DecodeReadLaunch(LaunchFlag{Value: host, Count: 1}, LaunchFlag{Value: "/app/tmp", Count: 1}, true); err == nil || selected != nil {
			t.Fatal("invalid host accepted", host)
		}
	}
	for _, path := range []string{"", "/", "relative", "/app/../tmp", "/app/tmp/", "/app//tmp", "/app/\x00tmp", "/app/\ntmp", "/app/\x7ftmp", "/" + strings.Repeat("x", 256), "/" + strings.Repeat("a/", 2048) + "z", "/app/\xff"} {
		if selected, err := DecodeReadLaunch(LaunchFlag{Value: "codex", Count: 1}, LaunchFlag{Value: path, Count: 1}, true); err == nil || selected != nil {
			t.Fatal("invalid canonical parent accepted")
		}
	}
}

func TestReadLaunchComposesOnlyASelection(t *testing.T) {
	var composed []ReadLaunch
	compose := func(read ReadLaunch) { composed = append(composed, read) }
	(*ReadLaunch)(nil).Compose(compose)
	if composed != nil {
		t.Fatal("an absent selection composed a read", composed)
	}
	selected := ReadLaunch{HostID: "codex", TrustedTemp: "/private/temp"}
	selected.Compose(compose)
	if len(composed) != 1 || composed[0] != selected {
		t.Fatal("selection lost", composed)
	}
}
