// Package filesystem implements descriptor-bound Computer workspace reads.
// Native authority is rechecked here independently of application admission.
package filesystem

import (
	"context"
	"strings"
	"unicode/utf8"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

const maxReadBytes = 256 * 1024

// Client owns no mutable authority or shared request state.
type Client struct {
	homeDirectory string
	filePolicy    authority.FilePolicy
	afterRead     func() // Package-private deterministic fault point; never configured by a caller.
	beforeTarget  func() // Package-private fault point before a read opens its target.
	searches      *searchGate
}

// New requires the trusted host home; it is never selected by a tool request.
func New(homeDirectory string) *Client {
	return &Client{homeDirectory: homeDirectory}
}

// NewWithFilePolicy is selected by trusted composition after the owner accepts
// the policy meaning. A tool request cannot choose this constructor. RootScoped
// removes built-in filename bans, not descriptor authority, explicit restrictions,
// no-follow/physical-root checks, byte limits, or compare-and-swap protection.
func NewWithFilePolicy(homeDirectory string, selected authority.FilePolicy) (*Client, error) {
	if !selected.Valid() {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if _, err := components(homeDirectory, true, false); err != nil {
		return nil, err
	}
	return &Client{
		homeDirectory: homeDirectory,
		filePolicy:    selected,
	}, nil
}

func refusal(code string) error {
	return &domain.AuthorityFailure{
		Code:   code,
		Source: "native-workspace",
		Retry:  "never",
	}
}

// permissionDenied is the category of a path the operating system refused.
const permissionDenied = "os_permission_denied"

// pathRefusal records only fixed categories, never native error text or paths.
func pathRefusal(stage, reason string) error {
	return &domain.AuthorityFailure{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Retry:  "never",
		Stage:  stage,
		Reason: reason,
	}
}

// Native request roots and approved ancestors require a named component,
// matching the TS adapter and safe_open.py. Pure authority accepts "/" for
// scope algebra; that alone does not establish native execution capability.
func components(value string, absolute, allowRoot bool) ([]string, error) {
	if allowRoot && value == "." && !absolute {
		return nil, nil
	}
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > 4096 || strings.Contains(value, "\\") || strings.HasSuffix(value, "/") || strings.HasPrefix(value, "/") != absolute {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if absolute {
		value = value[1:]
	}
	parts := strings.Split(value, "/")
	if len(parts) > 256 {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return nil, refusal("WORKSPACE_INVALID_REQUEST")
			}
		}
	}
	return parts, nil
}

func under(prefix, value []string) bool {
	return authority.ComparableWithin("/"+strings.Join(prefix, "/"), "/"+strings.Join(value, "/"))
}

type policy struct {
	denied [][]string
	exact  []string
}

func (w *Client) parsePolicy(d clientport.Descriptor) (policy, error) {
	p := policy{exact: d.ExactFilePaths}
	if w == nil || !w.filePolicy.Valid() || !d.FilePolicy.Valid() || d.FilePolicy != w.filePolicy {
		return p, refusal("WORKSPACE_INVALID_REQUEST")
	}
	home, err := components(w.homeDirectory, true, false)
	if err != nil {
		return p, err
	}
	root, err := components(d.Root, true, false)
	if err != nil {
		return p, err
	}
	var prefixes []string
	if w.filePolicy == authority.LegacyProtectedFiles {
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
			if under(absolute, root) {
				return p, refusal("WORKSPACE_PATH_REFUSED")
			}
			if under(root, absolute) {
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
		return p, refusal("WORKSPACE_POLICY_TOO_LARGE")
	}
	for _, path := range unique {
		parts, err := components(path, false, false)
		if err != nil {
			return p, err
		}
		p.denied = append(p.denied, parts)
	}
	for _, path := range d.ExactFilePaths {
		if _, err := components(path, false, false); err != nil {
			return p, err
		}
	}
	return p, nil
}
func (p policy) denies(parts []string) bool {
	for _, prefix := range p.denied {
		if under(prefix, parts) {
			return true
		}
	}
	return false
}
func (p policy) permitsFile(path string) bool {
	if p.exact == nil {
		return true
	}
	for _, allowed := range p.exact {
		if path == allowed {
			return true
		}
	}
	return false
}

func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return refusal("WORKSPACE_REQUEST_CANCELLED")
	}
	return nil
}
