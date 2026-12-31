//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Thread reads where one thread works, without its turns.
func (c *connection) Thread(ctx context.Context, id string) (domain.Thread, error) {
	var said map[string]json.RawMessage
	if err := c.within(ctx, func() (err error) {
		said, err = c.ask("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		return err
	}); err != nil {
		return domain.Thread{}, err
	}
	thread, _ := object(said, "thread")
	found, _ := str(thread, "id")
	project, _ := str(thread, "projectId")
	directory, _ := str(thread, "cwd")
	if found != id || project == "" || directory == "" {
		return domain.Thread{}, failure(domain.ObservationRefused)
	}
	return domain.Thread{ID: found, ProjectID: project, Directory: directory}, nil
}
