// Package policy is the file policy of one request: what it denies and admits.
package policy

import (
	"strings"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// Policy is the denied names of one request and, where it names its files, those files.
type Policy struct {
	denied [][]string
	Exact  []string
}

// Parse refuses a request whose policy is not the one that the client was made with.
func Parse(homeDirectory string, filePolicy authority.FilePolicy, d clientport.Descriptor) (Policy, error) {
	p := Policy{Exact: d.ExactFilePaths}
	if !filePolicy.Valid() || !d.FilePolicy.Valid() || d.FilePolicy != filePolicy {
		return p, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	home, err := walk.Components(homeDirectory, true, false)
	if err != nil {
		return p, err
	}
	root, err := walk.Components(d.Root, true, false)
	if err != nil {
		return p, err
	}
	var prefixes []string
	if filePolicy == authority.LegacyProtectedFiles {
		// Agent stores (.codex/.claude) follow ordinary owner/task grants, including
		// explicit exclusions. Their directory names alone never veto an approved root.
		mandatory := []string{".env", ".ssh", ".aws", ".gnupg", ".git", ".git-credentials", ".netrc", ".pypirc", ".docker/config.json", ".kube/config", "Library/Keychains"}
		prefixes = append(prefixes, mandatory...)
		// Repository .npmrc follows owner/task scope; only HOME/.npmrc is mandatory.
		for _, store := range append(append([]string{}, mandatory...), ".npmrc") {
			if store == ".env" || store == ".git" {
				continue
			}
			absolute := append(append([]string{}, home...), strings.Split(store, "/")...)
			if walk.Under(absolute, root) {
				return p, walk.Refusal("WORKSPACE_PATH_REFUSED")
			}
			if walk.Under(root, absolute) {
				prefixes = append(prefixes, strings.Join(absolute[len(root):], "/"))
			}
		}
	}
	prefixes = append(prefixes, d.DeniedPaths...)
	unique := make([]string, 0, len(prefixes))
	seen := map[string]bool{}
	for _, path := range prefixes {
		if !seen[path] {
			unique = append(unique, path)
			seen[path] = true
		}
	}
	if len(unique) > 64 || len(d.ExactFilePaths) > 1000 {
		return p, walk.Refusal("WORKSPACE_POLICY_TOO_LARGE")
	}
	for _, path := range unique {
		parts, err := walk.Components(path, false, false)
		if err != nil {
			return p, err
		}
		p.denied = append(p.denied, parts)
	}
	for _, path := range d.ExactFilePaths {
		if _, err := walk.Components(path, false, false); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Denies reports a path at or below a denied name.
func (p Policy) Denies(parts []string) bool {
	for _, prefix := range p.denied {
		if walk.Under(prefix, parts) {
			return true
		}
	}
	return false
}

// PermitsFile admits any file, or only those that the request names.
func (p Policy) PermitsFile(path string) bool {
	if p.Exact == nil {
		return true
	}
	for _, allowed := range p.Exact {
		if path == allowed {
			return true
		}
	}
	return false
}
