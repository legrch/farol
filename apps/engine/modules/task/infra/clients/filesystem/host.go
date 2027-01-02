//go:build unix

package filesystem

import (
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// The package and target an npm install of Codex vendors, as its own launcher
// picks them. Farol ships for macOS only.
var vendored = map[string]struct {
	name   string
	target string
}{
	"arm64": {"codex-darwin-arm64", "aarch64-apple-darwin"},
	"amd64": {"codex-darwin-x64", "x86_64-apple-darwin"},
}

// Places are where this account's Codex installations are, on this
// architecture. Without an absolute home only the fixed paths are searched.
func Places(architecture string) codex.Places {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return placesOf(home, architecture)
}

func placesOf(home, architecture string) codex.Places {
	places := codex.Places{Fixed: []codex.Place{
		{
			Path:   "/Applications/ChatGPT.app/Contents/Resources/codex",
			Source: codex.SourceChatGPTApp,
		},
		{
			Path:   "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex",
			Source: codex.SourceChatGPTApp,
		},
		{
			Path:   "/Applications/Codex.app/Contents/Resources/codex",
			Source: codex.SourceCodexApp,
		},
		{
			Path:   "/opt/homebrew/bin/codex",
			Source: codex.SourceHomebrew,
		},
		{
			Path:   "/usr/local/bin/codex",
			Source: codex.SourceHomebrew,
		},
	}}
	platform, known := vendored[architecture]
	if known && filepath.IsAbs(home) {
		places.Listings = []codex.Listing{{
			Directory: filepath.Join(home, ".nvm", "versions", "node"),
			Prefix:    "v",
			Source:    codex.SourceNPM,
			Suffix:    filepath.Join("lib", "node_modules", "@openai", "codex", "node_modules", "@openai", platform.name, "vendor", platform.target, "bin", "codex"),
		}}
	}
	return places
}
