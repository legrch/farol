package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	clientport "github.com/legrch/farol/modules/task/app/ports/client"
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
	// A stored item carries diffs and output, so evidence asks for far fewer of
	// them at once than other reads, to keep one reply within the transport's
	// bound, and for as many pages as reach the same number of items.
	evidencePageLimit = 10
	evidencePageCount = maxPages * pageSize / evidencePageLimit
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

// Evidence reads what stored history shows of one exact ended turn, on a client
// of its own which it closes. A reply too large for the transport ends that
// connection, and never the one that controls live work. grant is the check of
// this read; the client has no dispatch check and sends no work.
func (c *ProfileClients) Evidence(ctx context.Context, selection clientport.ProfileSelection, grant func(context.Context, task.Binding) error, b task.Binding, ref task.Reference) (Evidence, error) {
	client, err := c.New(SelectedProfile(selection), grant, nil)
	if err != nil || client == nil {
		return Evidence{}, task.ErrUnknown
	}
	out, err := client.evidence(ctx, b, ref)
	// An exit that is not proven leaves a connection nobody owns.
	if client.Close(context.WithoutCancel(ctx)) != nil {
		return Evidence{}, task.ErrUnknown
	}
	return out, err
}

// evidence reads the items of one exact ended turn under the checks of Observe.
// It only reads, admits and retains nothing, and is unknown when in doubt.
func (c *Client) evidence(parent context.Context, b task.Binding, ref task.Reference) (Evidence, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return Evidence{}, task.ErrUnknown
	}
	defer leave()
	if b != c.selection.Binding || !ref.Complete(task.Codex) || !providerID(ref.ThreadID) || !providerID(ref.TurnID) {
		return Evidence{}, task.ErrIdentity
	}
	// The message witness covers the order the items are asked in.
	if !c.message.valid(c.selection) {
		return Evidence{}, task.ErrUnknown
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
	// Paging stops while there is still time to check what was read, so that a
	// long turn is told as truncated and not as unknown.
	deadline, _ := ctx.Deadline()
	reserve := time.Until(deadline) / 4
	out, err := readEvidence(ctx, c.rpc, ref, b.Writer.Path, func() bool { return time.Until(deadline) < reserve })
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

// readEvidence follows the pages until the turn ends, the page bound or spent.
func readEvidence(ctx context.Context, read historyRead, ref task.Reference, root string, spent func() bool) (Evidence, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	named := map[string]bool{}
	out := Evidence{}
	missingExit, leftOut, more := false, false, true
	for page := 0; more && page < evidencePageCount && (page == 0 || !spent()); page++ {
		m, err := read(ctx, "thread/items/list", map[string]any{"threadId": ref.ThreadID, "turnId": ref.TurnID, "cursor": cursor, "limit": evidencePageLimit, "sortDirection": "asc"})
		if err != nil {
			return Evidence{}, err
		}
		rows, ok := array(m, "data", evidencePageLimit)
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
				if _, known := itemEnded(item); !known {
					return Evidence{}, protocolError()
				}
				command := commandExit(item)
				missingExit = missingExit || !command.HasExitCode
				out.CommandCount++
				if len(out.ReportedCommands) < maxCommands {
					out.ReportedCommands = append(out.ReportedCommands, command)
				}
			case "fileChange":
				completed, known := itemEnded(item)
				if !known {
					return Evidence{}, protocolError()
				}
				out.FileChangeCount++
				if !completed {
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

// itemEnded reads the status of a command or file change item: whether it is
// completed, and whether it is one of the four that CLI 0.177.4 names at all. Any
// other, or none, cannot be read.
func itemEnded(item map[string]json.RawMessage) (completed, known bool) {
	switch status, _ := str(item, "status"); status {
	case "completed":
		return true, true
	case "failed", "declined", "inProgress":
		return false, true
	}
	return false, false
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

// unprintable reports a character that could hide in a name or change how it is
// shown: control, format and line separating characters, those a renderer draws
// as nothing, and the replacement character, which stands where the real name was
// lost. U+FE0F stays on purpose: it only picks the emoji form of the character
// before it and is part of ordinary file names.
func unprintable(r rune) bool {
	return r != '\uFE0F' && (r == utf8.RuneError || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
		unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point))
}
