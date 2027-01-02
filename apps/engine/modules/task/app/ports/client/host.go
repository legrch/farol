package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Executables reads the local files that may be a Codex. It runs none of them.
type Executables interface {
	// Entry is what the name is, without following it.
	Entry(name string) codex.Entry
	// Resolve is the canonical path the name leads to, or why there is none.
	Resolve(name string) *ResolveResult
	// Versions are the names in one directory, none when it cannot be listed.
	Versions(directory string) []string
	// Identify reads one canonical file without following a link.
	Identify(ctx context.Context, path string) codex.Identified
}

type ResolveResult struct {
	Path    string
	Refusal codex.Refusal
}
