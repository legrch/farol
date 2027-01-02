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

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

const (
	maxCommands  = 64
	maxPaths     = 64
	maxPathBytes = 1024
	// A stored item carries diffs and output, so evidence asks for far fewer of
	// them at once than other reads, to keep one reply within the transport's
	// bound, and for as many pages as reach the same number of items.
	evidencePageLimit = 10
	evidencePageCount = catalogueclient.MaxPages * catalogueclient.PageSize / evidencePageLimit
	// A read with less time than this is not started.
	evidenceLeast = time.Second
)

// Evidence reads the items of one exact ended turn under the checks of Observe.
// It only reads, admits and retains nothing, and is unknown when in doubt. One
// reply too large for the transport ends this client's connection, so it is asked
// of a client opened for the read alone.
func (c *Client) Evidence(parent context.Context, input clientport.EvidenceParams) (task.TurnEvidence, error) {
	b, ref := input.Binding, input.At

	// A read that hangs must not use up its caller: it gets three quarters of
	// what the close of this client leaves.
	if deadline, ok := parent.Deadline(); ok {
		share := (time.Until(deadline) - closeBudget) * 3 / 4
		if share < evidenceLeast {
			return task.TurnEvidence{}, domain.ErrUnknown
		}
		bounded, cancel := context.WithTimeout(parent, share)
		defer cancel()
		parent = bounded
	}
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	defer leave()
	if b != c.selection.Binding || !ref.Complete(task.Codex) || !codex.Identifier(ref.ThreadID) || !codex.Identifier(ref.TurnID) {
		return task.TurnEvidence{}, domain.ErrIdentity
	}
	// The message witness covers the order the items are asked in.
	if !selectionclient.ValidMessage(c.message, c.selection) {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	if err := c.verify(ctx); err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	if err := c.ensure(ctx); err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if err := readThread(ctx, c.rpc, b, ref.ThreadID); err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	lifecycle, err := readTurn(ctx, c.rpc, ref)
	if err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	if lifecycle == task.Running {
		return task.TurnEvidence{}, domain.ErrState
	}
	// Paging stops while there is still time to check what was read, so that a
	// long turn is told as truncated and not as unknown.
	deadline, _ := ctx.Deadline()
	reserve := time.Until(deadline) / 4
	out, err := readEvidence(ctx, c.rpc, ref, b.Writer.Path, func() bool { return time.Until(deadline) < reserve })
	if err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	// As in Observe: the pages are not atomic, so membership and account are
	// checked again before anything is disclosed.
	if err := readThread(ctx, c.rpc, b, ref.ThreadID); err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	if err := c.current(ctx, epoch); err != nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	out.Reference, out.Lifecycle = ref, lifecycle
	return out, nil
}

// readEvidence follows the pages until the turn ends, the page bound or spent.
func readEvidence(ctx context.Context, read historyRead, ref task.Reference, root string, spent func() bool) (task.TurnEvidence, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	named := map[string]bool{}
	out := task.TurnEvidence{}
	missingExit, leftOut, more := false, false, true
	for page := 0; more && page < evidencePageCount && (page == 0 || !spent()); page++ {
		m, err := read(ctx, "thread/items/list", map[string]any{
			"threadId":      ref.ThreadID,
			"turnId":        ref.TurnID,
			"cursor":        cursor,
			"limit":         evidencePageLimit,
			"sortDirection": "asc",
		})
		if err != nil {
			return task.TurnEvidence{}, err
		}
		rows, ok := fields.Array(m, "data", evidencePageLimit)
		if !ok {
			return task.TurnEvidence{}, domain.ErrProxyProtocol
		}
		for _, raw := range rows {
			r, err := fields.Parse(raw)
			if err != nil {
				return task.TurnEvidence{}, domain.ErrProxyProtocol
			}
			item, ok := fields.Object(r, "item")
			id, haveID := fields.Text(item, "id")
			kind, haveKind := fields.Text(item, "type")
			if !fields.Equals(r, "turnId", ref.TurnID) || !ok || !haveID || !codex.Identifier(id) || ids[id] || !haveKind {
				return task.TurnEvidence{}, domain.ErrProxyProtocol
			}
			ids[id] = true
			switch kind {
			case "commandExecution":
				if _, known := itemEnded(item); !known {
					return task.TurnEvidence{}, domain.ErrProxyProtocol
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
					return task.TurnEvidence{}, domain.ErrProxyProtocol
				}
				out.FileChangeCount++
				if fields.Equals(item, "status", "failed") {
					out.FailedFileChangeCount++
				}
				if !completed {
					continue
				}
				paths, err := changedPaths(item)
				if err != nil {
					return task.TurnEvidence{}, err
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
		n, done, ok := fields.Next(m)
		if !ok || seen[n] {
			return task.TurnEvidence{}, domain.ErrProxyProtocol
		}
		if !done {
			seen[n] = true
			cursor = n
		}
		more = !done
	}
	out.Gaps = []task.EvidenceGap{task.GapChangedPaths, task.GapCommandLines, task.GapHistory}
	if missingExit {
		out.Gaps = append(out.Gaps, task.GapExitCodes)
	}
	if out.OtherCount > 0 {
		out.Gaps = append(out.Gaps, task.GapOtherItems)
	}
	if more || leftOut || out.CommandCount > len(out.ReportedCommands) {
		out.Gaps = append(out.Gaps, task.GapTruncated)
	}
	return out, nil
}

// itemEnded reads the status of a command or file change item: whether it is
// completed, and whether it is one of the four that CLI 0.177.4 names at all. Any
// other, or none, cannot be read.
func itemEnded(item map[string]json.RawMessage) (completed, known bool) {
	switch status, _ := fields.Text(item, "status"); status {
	case "completed":
		return true, true
	case "failed", "declined", "inProgress":
		return false, true
	}
	return false, false
}

// commandExit reads a stored command as execution events read an announced one.
func commandExit(item map[string]json.RawMessage) task.ReportedCommand {
	code, ok := providerclient.CommandExit(item)
	return task.ReportedCommand{
		ReportedExitCode: code,
		HasExitCode:      ok,
	}
}

// changedPaths reads the paths of one file change item: path and, for a move,
// move_path. The diff is never decoded.
func changedPaths(item map[string]json.RawMessage) ([]string, error) {
	// The frame that carried the item bounds how many changes it can hold.
	changes, ok := fields.Array(item, "changes", math.MaxInt)
	if !ok {
		return nil, domain.ErrProxyProtocol
	}
	paths := []string{}
	for _, raw := range changes {
		change, err := fields.Parse(raw)
		if err != nil {
			return nil, domain.ErrProxyProtocol
		}
		path, havePath := fields.Text(change, "path")
		kind, ok := fields.Object(change, "kind")
		action, _ := fields.Text(kind, "type")
		if !havePath || !ok || action != "add" && action != "delete" && action != "update" {
			return nil, domain.ErrProxyProtocol
		}
		paths = append(paths, path)
		if moved, present := kind["move_path"]; action == "update" && present && !bytes.Equal(moved, []byte("null")) {
			target, ok := fields.Text(kind, "move_path")
			if !ok {
				return nil, domain.ErrProxyProtocol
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
