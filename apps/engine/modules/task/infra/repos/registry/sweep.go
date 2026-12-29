//go:build darwin || linux

package registry

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

const inputs = "product-agent-inputs"

func inputName(id string) string {
	return fmt.Sprintf("%x.json", sha256.Sum256([]byte(id)))
}

// Sweep runs under the registry lock. No current writer creates an input, so
// the confirmed inventory at Open covers interrupted closes as well.
func (o *owned) Sweep(ctx context.Context, state registry.Stored) error {
	o.calls.Lock()
	defer o.calls.Unlock()
	if err := o.usable(ctx); err != nil {
		return err
	}
	root, err := os.OpenFile(o.state, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer root.Close()
	parent := directoryHandle{root, o.state}
	dir, err := parent.open(inputs, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	var info unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &info); err != nil {
		return err
	}
	if int(info.Uid) != os.Geteuid() || uint32(info.Mode)&0o077 != 0 {
		return repo.ErrRegistryUnsafe
	}
	held := make(map[string]bool, len(state.Tasks))
	for _, task := range state.Tasks {
		held[inputName(task.ID)] = true
	}
	d := directoryHandle{dir, filepath.Join(o.state, inputs)}
	var failed bool
	for {
		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if err := o.usable(ctx); err != nil {
				return err
			}
			if held[name] || !strings.HasSuffix(name, ".json") || !digest.Valid(strings.TrimSuffix(name, ".json")) {
				continue
			}
			if err := d.removeInput(name); err != nil {
				failed = true
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if failed {
		return repo.ErrRegistryUnsafe
	}
	return nil
}

func (d directoryHandle) removeInput(name string) error {
	before, err := d.stat(name)
	if err != nil || !before.private || before.size > 32*1024 {
		return repo.ErrRegistryUnsafe
	}
	data, err := d.read(name)
	if err != nil || !agentInput(data, name) {
		return repo.ErrRegistryUnsafe
	}
	if now, err := d.stat(name); err != nil || now != before {
		return repo.ErrRegistryUnsafe
	}
	if err := d.named(); err != nil {
		return err
	}
	return d.remove(name)
}

// A digest alone could name somebody else's JSON. Match the old writer's
// envelope and the identity it used for the name, without using the payload.
func agentInput(data []byte, name string) bool {
	value, ok := codec.Parse(data)
	var r reader
	root := r.object(value, []string{"schema", "kind", "input"})
	if !ok || r.bad || root["kind"] != "product_agent_input" {
		return false
	}
	keys := []string{"taskId", "sessionId", "assignmentId", "authorityId", "parentParticipantId",
		"agentParticipantId", "taskEpoch", "generation", "workspaceId", "objective", "computerGeneration",
		"executableSha256", "schemaSha256", "buildId", "expiresAt", "createdAt"}
	switch r.integer(root["schema"]) {
	case 1:
		keys = append(keys, "focusPath")
	case 2:
		keys = append(keys, "scope", "excludedPaths")
	default:
		return false
	}
	input := r.object(root["input"], keys)
	id := r.filled(input["taskId"])
	return !r.bad && inputName(id) == name
}
