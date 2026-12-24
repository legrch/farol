package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	task "github.com/legrch/farol/modules/task/domain/task"
)

// Gap names one thing the stored items of a turn do not settle.
type Gap string

// The first three are in every answer: what is read here settles none of them.
const (
	// A command writes files without a file change item, and a change that failed
	// can leave some written, so the paths given are never all that changed.
	GapChangedPaths Gap = "changed_paths"
	// What a command ran is not read, so which commands checked anything is not
	// known.
	GapCommandLines Gap = "command_lines"
	// A command still running when the turn ends is listed only once it ends, and
	// nothing proves that stored history keeps every command and change, so none
	// counted does not mean none happened.
	GapHistory Gap = "history_completeness"
	// Some command has no exit code.
	GapExitCodes Gap = "exit_codes"
	// Some item of a kind not read here may have done work.
	GapOtherItems Gap = "other_items"
	// A bound was reached: counts are lower bounds or commands or paths are left
	// out.
	GapTruncated Gap = "truncated"
)

const (
	maxCommands  = 64
	maxPaths     = 64
	maxPathBytes = 1024
)

// ReportedCommand is one command item. ReportedExitCode is what Codex stored and
// means something only with HasExitCode.
type ReportedCommand struct {
	ReportedExitCode int
	HasExitCode      bool
}

// Evidence is what stored history shows of the work of one ended turn. What it
// calls reported is as Codex stored it: Farol has seen no process exit and has
// looked at no file. A path is a file name of the owner's project, relative to
// the writer root, and may name a file that a move or a delete took away. It
// holds no other vendor text: no file content, diff, command line or output.
type Evidence struct {
	Reference        task.Reference
	Lifecycle        task.Lifecycle
	ReportedCommands []ReportedCommand // the first maxCommands, in stored order
	CommandCount     int
	// ReportedPaths holds the first maxPaths distinct names of completed file
	// changes, in stored order. A move names both its old and its new one.
	ReportedPaths []string
	// UnnamedPathCount counts the mentions of a path that is not given: outside
	// the writer root, no printable name of at most maxPathBytes, or past
	// maxPaths.
	UnnamedPathCount int
	FileChangeCount  int // file change items, applied or not
	OtherCount       int
	Gaps             []Gap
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
	out, err := readEvidence(ctx, c.rpc, ref, b.Writer.Path)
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

func readEvidence(ctx context.Context, read historyRead, ref task.Reference, root string) (Evidence, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	named := map[string]bool{}
	out := Evidence{}
	missingExit, leftOut, more := false, false, true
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
				if len(out.ReportedCommands) < maxCommands {
					out.ReportedCommands = append(out.ReportedCommands, command)
				}
			case "fileChange":
				out.FileChangeCount++
				if !equals(item, "status", "completed") {
					continue
				}
				paths, err := changedPaths(item)
				if err != nil {
					return Evidence{}, err
				}
				for _, path := range paths {
					name, ok := projectName(root, path)
					switch {
					case !ok:
						out.UnnamedPathCount++
					case named[name]:
					case len(out.ReportedPaths) < maxPaths:
						named[name] = true
						out.ReportedPaths = append(out.ReportedPaths, name)
					default:
						out.UnnamedPathCount++
						leftOut = true
					}
				}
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
	if more || leftOut || out.CommandCount > len(out.ReportedCommands) {
		out.Gaps = append(out.Gaps, GapTruncated)
	}
	return out, nil
}

// commandExit takes the exit code of a command that ran to an end, which Codex
// marks completed, or failed when the code is not zero. A declined or running one
// has none. Codex also marks a command it could not start failed and gives it -1,
// which is no exit code.
func commandExit(item map[string]json.RawMessage) ReportedCommand {
	var code int
	if !equals(item, "status", "completed") && !equals(item, "status", "failed") || bytes.Equal(item["exitCode"], []byte("null")) ||
		json.Unmarshal(item["exitCode"], &code) != nil || code < 0 || code > 255 {
		return ReportedCommand{}
	}
	return ReportedCommand{ReportedExitCode: code, HasExitCode: true}
}

// changedPaths reads the paths of one file change item: path and, for a move,
// move_path. The diff is never decoded.
func changedPaths(item map[string]json.RawMessage) ([]string, error) {
	// The frame that carried the item bounds how many changes it can hold.
	changes, ok := array(item, "changes", math.MaxInt)
	if !ok {
		return nil, protocolError()
	}
	paths := []string{}
	for _, raw := range changes {
		change, err := parse(raw)
		if err != nil {
			return nil, err
		}
		path, havePath := str(change, "path")
		kind, ok := object(change, "kind")
		action, _ := str(kind, "type")
		if !havePath || !ok || action != "add" && action != "delete" && action != "update" {
			return nil, protocolError()
		}
		paths = append(paths, path)
		if moved, present := kind["move_path"]; action == "update" && present && !bytes.Equal(moved, []byte("null")) {
			target, ok := str(kind, "move_path")
			if !ok {
				return nil, protocolError()
			}
			paths = append(paths, target)
		}
	}
	return paths, nil
}

// projectName gives a stored path as a name under root. Codex stores absolute,
// clean paths; any other form is not one that can be placed. The check is by
// name only and reads no file.
func projectName(root, path string) (string, bool) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", false
	}
	name, err := filepath.Rel(root, path)
	if err != nil || name == "." || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
		return "", false
	}
	name = filepath.ToSlash(name)
	return name, len(name) <= maxPathBytes && !strings.ContainsFunc(name, unprintable)
}

// unprintable reports a character that could change how a name is shown, and the
// replacement character, which stands where the real name was lost.
func unprintable(r rune) bool {
	return r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
}
