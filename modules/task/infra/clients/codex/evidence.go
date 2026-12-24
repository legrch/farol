package codex

import (
	"bytes"
	"context"
	"encoding/json"

	task "github.com/legrch/farol/modules/task/domain/task"
)

// Gap names one thing the stored items of a turn do not settle.
type Gap string

// The first three are in every answer: the repository proves no vendor field or
// promise that would settle them.
const (
	// No field of a file change item is proven, and a command may write without
	// one, so no changed path is named.
	GapChangedPaths Gap = "changed_paths"
	// No field holding what a command ran is proven, so which commands checked
	// anything is not known.
	GapCommandLines Gap = "command_lines"
	// Nothing proves that stored history keeps every command and change, so none
	// counted does not mean none happened.
	GapHistory Gap = "history_completeness"
	// Some command has no exit code.
	GapExitCodes Gap = "exit_codes"
	// Some item of a kind not read here may have done work.
	GapOtherItems Gap = "other_items"
	// A bound was reached: counts are lower bounds or commands are left out.
	GapTruncated Gap = "truncated"
)

const maxCommands = 64

// Command is one command item. ExitCode means something only with HasExitCode.
type Command struct {
	ExitCode    int
	HasExitCode bool
}

// Evidence is what stored history shows of the work of one ended turn. It holds
// counts, exit codes and gaps, and no other vendor text: no file content, path,
// command line or output.
type Evidence struct {
	Reference       task.Reference
	Lifecycle       task.Lifecycle
	Commands        []Command // the first maxCommands, in stored order
	CommandCount    int
	FileChangeCount int // file change items, applied or not
	OtherCount      int
	Gaps            []Gap
}

// Evidence reads the items of one exact ended turn under the checks of Observe.
// It only reads, admits and retains nothing, and is unknown when in doubt.
func (c *Client) Evidence(parent context.Context, b task.Binding, ref task.Reference) (Evidence, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return Evidence{}, task.ErrUnknown
	}
	defer leave()
	if b != c.selection.Binding || !ref.Complete(task.Codex) || !providerID(ref.ThreadID) || !providerID(ref.TurnID) {
		return Evidence{}, task.ErrIdentity
	}
	if err := c.verify(ctx); err != nil {
		return Evidence{}, task.ErrUnknown
	}
	if err := c.ensure(ctx); err != nil {
		return Evidence{}, task.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if err := readThread(ctx, c.rpc, b, ref.ThreadID); err != nil {
		return Evidence{}, task.ErrUnknown
	}
	lifecycle, err := readTurn(ctx, c.rpc, ref)
	if err != nil {
		return Evidence{}, task.ErrUnknown
	}
	if lifecycle == task.Running {
		return Evidence{}, task.ErrState
	}
	out, err := readEvidence(ctx, c.rpc, ref)
	if err != nil {
		return Evidence{}, task.ErrUnknown
	}
	// As in Observe: the pages are not atomic, so membership and account are
	// checked again before anything is disclosed.
	if err := readThread(ctx, c.rpc, b, ref.ThreadID); err != nil {
		return Evidence{}, task.ErrUnknown
	}
	if err := c.current(ctx, epoch); err != nil {
		return Evidence{}, task.ErrUnknown
	}
	out.Reference, out.Lifecycle = ref, lifecycle
	return out, nil
}

func readEvidence(ctx context.Context, read historyRead, ref task.Reference) (Evidence, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	out := Evidence{}
	missingExit, more := false, true
	for page := 0; more && page < maxPages; page++ {
		m, err := read(ctx, "thread/items/list", map[string]any{"threadId": ref.ThreadID, "turnId": ref.TurnID, "cursor": cursor, "limit": pageSize})
		if err != nil {
			return Evidence{}, err
		}
		rows, ok := array(m, "data", pageSize)
		if !ok {
			return Evidence{}, protocolError()
		}
		for _, raw := range rows {
			r, err := parse(raw)
			if err != nil {
				return Evidence{}, err
			}
			item, ok := object(r, "item")
			id, haveID := str(item, "id")
			kind, haveKind := str(item, "type")
			if !equals(r, "turnId", ref.TurnID) || !ok || !haveID || !providerID(id) || ids[id] || !haveKind {
				return Evidence{}, protocolError()
			}
			ids[id] = true
			switch kind {
			case "commandExecution":
				command := commandExit(item)
				missingExit = missingExit || !command.HasExitCode
				out.CommandCount++
				if len(out.Commands) < maxCommands {
					out.Commands = append(out.Commands, command)
				}
			case "fileChange":
				out.FileChangeCount++
			case "agentMessage", "userMessage", "reasoning":
			default:
				out.OtherCount++
			}
		}
		n, done, ok := next(m)
		if !ok || seen[n] {
			return Evidence{}, protocolError()
		}
		if !done {
			seen[n] = true
			cursor = n
		}
		more = !done
	}
	out.Gaps = []Gap{GapChangedPaths, GapCommandLines, GapHistory}
	if missingExit {
		out.Gaps = append(out.Gaps, GapExitCodes)
	}
	if out.OtherCount > 0 {
		out.Gaps = append(out.Gaps, GapOtherItems)
	}
	if more || out.CommandCount > len(out.Commands) {
		out.Gaps = append(out.Gaps, GapTruncated)
	}
	return out, nil
}

// commandExit accepts the one exit code that execution events also accept: an
// integer 0 to 255 of a completed command.
func commandExit(item map[string]json.RawMessage) Command {
	var code int
	if !equals(item, "status", "completed") || bytes.Equal(item["exitCode"], []byte("null")) ||
		json.Unmarshal(item["exitCode"], &code) != nil || code < 0 || code > 255 {
		return Command{}
	}
	return Command{ExitCode: code, HasExitCode: true}
}
