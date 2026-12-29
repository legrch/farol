package config

import "strings"

// Path takes clean absolute launch paths. The two private channels share the
// layout beside the state directory, each under its own profile.
func Path(build, home, state string) string {
	switch build {
	case "preview":
		if strings.HasPrefix(home, "/") {
			return home + "/.codex/config.toml"
		}
	case "dev", "owner-preview":
		if strings.HasPrefix(state, "/") {
			return state[:strings.LastIndexByte(state, '/')] + "/farol-private/codex-home/config.toml"
		}
	}
	return ""
}
