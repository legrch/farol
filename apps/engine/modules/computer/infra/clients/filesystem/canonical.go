package filesystem

import "context"

// Canonical answers nothing for a path that does not resolve.
func (c Codex) Canonical(ctx context.Context, path string) string {
	canonical, err := c.look(ctx, path)
	if err != nil {
		return ""
	}
	return canonical
}
