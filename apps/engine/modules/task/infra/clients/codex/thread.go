//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Thread reads where one thread works, without its turns.
func (c *connection) Thread(ctx context.Context, id string) (codex.Thread, error) {
	var said map[string]json.RawMessage
	if err := c.within(ctx, func() (err error) {
		said, err = c.ask("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		return err
	}); err != nil {
		return codex.Thread{}, err
	}
	thread, _ := object(said, "thread")
	found, _ := str(thread, "id")
	project, _ := str(thread, "projectId")
	directory, _ := str(thread, "cwd")
	if found != id || project == "" || directory == "" {
		return codex.Thread{}, failure(codex.ObservationRefused)
	}
	return codex.Thread{ID: found, ProjectID: project, Directory: directory}, nil
}
