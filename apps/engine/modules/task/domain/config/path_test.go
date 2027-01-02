package config

import "testing"

func TestLaunch(t *testing.T) {
	for _, tc := range []struct {
		build string
		home  string
		state string
		want  string
	}{
		{"preview", "/owner", "/profile/state", "/owner/.codex/config.toml"},
		{"dev", "/owner", "/dev/state", "/dev/farol-private/codex-home/config.toml"},
		{"owner-preview", "/owner", "/preview/state", "/preview/farol-private/codex-home/config.toml"},
		{"dev", "/owner", "", ""}, {"owner-preview", "/owner", "relative", ""}, {"preview", "", "/profile/state", ""},
		{"", "/owner", "/profile/state", ""}, {"bogus", "/owner", "/profile/state", ""},
	} {
		if got := Path(tc.build, tc.home, tc.state); got != tc.want {
			t.Errorf("%+v => %q", tc, got)
		}
	}
}
