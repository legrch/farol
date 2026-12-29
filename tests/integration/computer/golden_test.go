//go:build darwin || linux

// Package computer_test holds the Go owners of the launch root to the rows the
// TypeScript owners recorded before they were deleted. A row's
// tree is what TypeScript leaves, so Go reads it here; the tree a call leaves
// is compared byte for byte, so TypeScript reads what Go writes. Where Go
// differs on purpose, testdata/<owner>.differs.json says why and what it
// answers and leaves instead.
package computer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	lifetimes "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	proven "github.com/legrch/farol/apps/engine/modules/computer/domain/receipt"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	receiptfiles "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/receipt"
	"github.com/legrch/farol/pkg/ipc"
)

type node struct {
	Path string  `json:"path"`
	Dir  *string `json:"dir,omitempty"`
	File *string `json:"file,omitempty"`
	Mode string  `json:"mode,omitempty"`
	Link *string `json:"link,omitempty"`
}

type script struct {
	Calls   [][]string `json:"calls"`
	Answers []string   `json:"answers"`
	After   []node     `json:"after"`
}

type row struct {
	Name    string   `json:"name"`
	Tree    []node   `json:"tree"`
	Scripts []script `json:"scripts"`
}

// difference is where Go answers a row otherwise than was recorded. Each of its
// scripts stands for the recorded one with the same calls.
type difference struct {
	Name    string   `json:"name"`
	Why     string   `json:"why"`
	Scripts []script `json:"scripts"`
}

func decode(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err == nil {
		err = json.Unmarshal(raw, into)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// differences are those of one owner, by row and calls.
func differences(t *testing.T, name string) map[string]script {
	t.Helper()
	var listed []difference
	if _, err := os.Stat(filepath.Join("testdata", name+".differs.json")); err == nil {
		decode(t, name+".differs.json", &listed)
	}
	found := map[string]script{}
	for _, each := range listed {
		if each.Why == "" {
			t.Fatal("no reason for", each.Name)
		}
		for _, one := range each.Scripts {
			found[fmt.Sprintf("%s %q", each.Name, one.Calls)] = one
		}
	}
	return found
}

// owner answers one call on one launch root, remembering what its process would.
type owner func(method string, args []string) string

func argument(args []string, n int) string {
	if n < len(args) {
		return args[n]
	}
	return ""
}

func mode(t *testing.T, text string) fs.FileMode {
	t.Helper()
	value, err := strconv.ParseUint(text, 8, 32)
	if err != nil {
		t.Fatal(err)
	}
	return fs.FileMode(value)
}

func materialize(t *testing.T, root string, tree []node) {
	t.Helper()
	for _, n := range tree {
		target := filepath.Join(root, n.Path)
		var err error
		switch {
		case n.Dir != nil:
			if err = os.Mkdir(target, 0o700); err == nil {
				err = os.Chmod(target, mode(t, *n.Dir))
			}
		case n.Link != nil:
			err = os.Symlink(*n.Link, target)
		default:
			if err = os.WriteFile(target, []byte(*n.File), 0o600); err == nil {
				err = os.Chmod(target, mode(t, n.Mode))
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

var (
	clocks     = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z`)
	identities = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// normal hides clock readings and new identities, which are not the format.
func normal(text, known string) string {
	hide := func(pattern *regexp.Regexp, with string) {
		text = pattern.ReplaceAllStringFunc(text, func(value string) string {
			if strings.Contains(known, value) {
				return value
			}
			return with
		})
	}
	hide(clocks, "<time>")
	hide(identities, "<uuid>")
	return text
}

func snapshot(t *testing.T, root, known, relative string) []node {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, relative))
	if err != nil {
		t.Fatal(err)
	}
	nodes := []node{}
	for _, entry := range entries {
		at := filepath.Join(relative, entry.Name())
		target := filepath.Join(root, at)
		info, err := os.Lstat(target)
		if err != nil {
			t.Fatal(err)
		}
		permissions := strconv.FormatUint(uint64(info.Mode().Perm()), 8)
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(target)
			if err != nil {
				t.Fatal(err)
			}
			nodes = append(nodes, node{Path: normal(at, known), Link: &link})
		case info.IsDir():
			nodes = append(nodes, node{Path: normal(at, known), Dir: &permissions})
			nodes = append(nodes, snapshot(t, root, known, at)...)
		default:
			raw, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			text := normal(string(raw), known)
			nodes = append(nodes, node{Path: normal(at, known), File: &text, Mode: permissions})
		}
	}
	return nodes
}

func code(err error) string {
	var known *failure.Error
	if !errors.As(err, &known) {
		return err.Error()
	}
	switch name := known.Code(); {
	case strings.HasSuffix(name, "_UNAVAILABLE"), strings.HasSuffix(name, "_UNCONFIRMED") &&
		name != "CONNECTOR_VERIFICATION_CLEANUP_UNCONFIRMED":
		return "IO"
	case name == "EXECUTION_FENCE_RECORD_INVALID":
		return "INVALID"
	default:
		return name
	}
}

func said(err error, value string) string {
	if err != nil {
		return code(err)
	}
	return value
}

func fence(t *testing.T, root string) owner {
	ctx := context.Background()
	open := func() *service.Service {
		repo, err := files.New(root)
		if err != nil {
			t.Fatal(err)
		}
		return service.New(repo, time.Now)
	}
	current := open()
	var held repo.FenceLock
	return func(method string, args []string) string {
		first := argument(args, 0)
		switch method {
		case "admit", "hold":
			result, err := service.Borrow(current).Admit(ctx, nil)
			if err == nil {
				if method == "hold" {
					held = result
				} else {
					err = result.Release()
				}
			}
			return said(err, "admitted")
		case "drop":
			return said(held.Release(), "done")
		case "raise":
			_, err := current.Raise(ctx, service.RaiseCommand{Operation: domain.Operation{ID: first, Task: argument(args, 1)}})
			return said(err, "done")
		case "lower":
			_, err := current.Lower(ctx, service.LowerCommand{OperationID: first})
			return said(err, "done")
		case "release":
			_, err := current.Release(ctx, service.ReleaseCommand{TaskID: first})
			return said(err, "done")
		case "reconcile":
			var unresolved []domain.Operation
			for _, pair := range args {
				id, task, _ := strings.Cut(pair, "/")
				unresolved = append(unresolved, domain.Operation{ID: id, Task: task})
			}
			_, err := current.Reconcile(ctx, service.ReconcileCommand{Unresolved: unresolved})
			return said(err, "done")
		case "reserve":
			_, err := current.Reserve(ctx, service.ReserveCommand{OperationID: first})
			return said(err, "done")
		case "clear":
			_, err := current.Clear(ctx, service.ClearCommand{OperationID: first})
			return said(err, "done")
		case "quarantine":
			_, err := current.Quarantine(ctx, service.QuarantineCommand{OperationID: first})
			return said(err, "done")
		case "archive":
			result, err := current.Archive(ctx, service.ArchiveCommand{})
			return said(err, strconv.FormatBool(err == nil && result.Interrupted))
		case "drain":
			result, err := current.Drain(ctx, service.DrainCommand{})
			if err == nil {
				err = result.Lock.Release()
			}
			return said(err, "done")
		case "restart":
			current = open()
			return "done"
		}
		t.Fatalf("unknown call %s", method)
		return ""
	}
}

var errAdmission = errors.New("FRESH_ADMISSION_FAILED")

func lifecycle(t *testing.T, root string) owner {
	ctx := context.Background()
	open := func() *lifetimes.Service {
		history, err := files.New(root)
		if err != nil {
			t.Fatal(err)
		}
		repo, err := markers.New(root)
		if err != nil {
			t.Fatal(err)
		}
		current, err := lifetimes.New(repo, service.Borrow(service.New(history, time.Now)))
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	current := open()
	// The revision a desktop that is up to date carries. It reads no marker.
	seen := func() lifetimes.Revision {
		now, err := current.Proof(ctx, lifetimes.ProofQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return now.Revision
	}
	var member *lifetimes.Member
	// The waits the TypeScript side bounds with a millisecond.
	const short = time.Millisecond
	return func(method string, args []string) string {
		first := argument(args, 0)
		switch method {
		case "prepare":
			_, err := current.Prepare(ctx, lifetimes.PrepareCommand{Digest: first, Seen: seen()})
			return said(err, "done")
		case "join":
			result, err := current.Join(ctx, lifetimes.JoinCommand{Digest: first})
			if err == nil {
				member = result.Member
			}
			return said(err, "done")
		case "leave":
			if member == nil {
				return "done"
			}
			_, err := current.Leave(ctx, lifetimes.LeaveCommand{Member: member, EffectsUnresolved: first == "unresolved"})
			return said(err, "done")
		case "stop":
			_, err := current.Stop(ctx, lifetimes.StopCommand{})
			return said(err, "done")
		case "wait":
			_, err := current.Wait(ctx, lifetimes.WaitCommand{Patience: short})
			return said(err, "done")
		case "confirm":
			_, err := current.Confirm(ctx, lifetimes.ConfirmCommand{Seen: seen(), Patience: short})
			return said(err, "done")
		case "observe":
			result, err := current.Observe(ctx, lifetimes.ObserveQuery{})
			if err != nil {
				return code(err)
			}
			return "stopping=" + strconv.FormatBool(result.Stopping) + " unconfirmed=" + strconv.FormatBool(result.Unconfirmed)
		case "proof":
			result, err := current.Proof(ctx, lifetimes.ProofQuery{})
			if err != nil || result.Proof == nil {
				return said(err, "none")
			}
			return "stop=" + strconv.Itoa(result.Proof.Stop) + " preparation=" + strconv.Itoa(result.Proof.Preparation)
		case "fresh":
			_, err := current.Fresh(ctx, lifetimes.FreshCommand{Patience: short, Admit: func(context.Context) error {
				if first == "fail" {
					return errAdmission
				}
				return nil
			}})
			// A failure after a revocation is classified, never renamed.
			if errors.Is(err, errAdmission) {
				return errAdmission.Error()
			}
			return said(err, "done")
		case "notice":
			result, err := current.Observe(ctx, lifetimes.ObserveQuery{})
			return said(err, strconv.FormatBool(err == nil && result.Interrupted))
		case "restart":
			current = open()
			return "done"
		}
		t.Fatalf("unknown call %s", method)
		return ""
	}
}

func receipt(t *testing.T, root string) owner {
	ctx := context.Background()
	repo, err := receiptfiles.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	const parent, effect = "44444444-4444-4444-8444-444444444444", "55555555-5555-4555-8555-555555555555"
	return func(method string, args []string) string {
		switch method {
		case "read":
			result, err := repo.Read()
			if err != nil {
				return code(err)
			}
			if result == nil {
				return "absent"
			}
			text, err := ipc.Stringify(result)
			return said(err, string(text))
		case "clear":
			return said(repo.Clear(ctx), "done")
		case "confirm":
			named := argument(args, 0)
			if named == "" {
				named = parent
			}
			result, err := repo.Remove(ctx, named, effect)
			if err != nil {
				return code(err)
			}
			prior := result.Prior
			if prior == "" {
				prior = "null"
			}
			return "verified-absent prior=" + prior
		case "check":
			generation, err := strconv.ParseInt(argument(args, 0), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			result, err := repo.Read()
			if err != nil {
				return code(err)
			}
			if result == nil {
				return "absent"
			}
			verdict := result.Judge(proven.Expectation{
				ComputerGeneration: generation, ChallengeSHA256: argument(args, 1), PreparedAt: argument(args, 2),
				Approved: strings.Split(argument(args, 3), ","), Workspace: argument(args, 4),
			})
			if verdict == proven.Attached {
				return "attached"
			}
			return string(verdict)
		}
		t.Fatalf("unknown call %s", method)
		return ""
	}
}

// Of every row, Go differs in one more thing on purpose: a fresh start takes back
// the empty mutation directory of a holder that died, which the TypeScript left
// in place with the fence shut.
func reclaimed(calls [][]string, after []node) []node {
	if !slices.ContainsFunc(calls, func(call []string) bool { return call[0] == "archive" }) {
		return after
	}
	return slices.DeleteFunc(slices.Clone(after), func(n node) bool { return n.Path == "execution-fence-mutation.lock" })
}

func TestGoOwnersAnswerAsTheTypeScriptRecorded(t *testing.T) {
	for name, open := range map[string]func(*testing.T, string) owner{
		"fence":     fence,
		"lifecycle": lifecycle,
		"receipt":   receipt,
	} {
		var rows []row
		decode(t, name+".json", &rows)
		differs := differences(t, name)
		unused := maps.Clone(differs)
		if len(rows) == 0 {
			t.Fatal("no rows")
		}
		for _, each := range rows {
			t.Run(name+"/"+each.Name, func(t *testing.T) {
				known, err := json.Marshal(each.Tree)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range each.Scripts {
					key := fmt.Sprintf("%s %q", each.Name, want.Calls)
					changed, listed := differs[key]
					root, err := filepath.EvalSymlinks(t.TempDir())
					if err == nil {
						err = os.Chmod(root, 0o700)
					}
					if err != nil {
						t.Fatal(err)
					}
					materialize(t, root, each.Tree)
					call := open(t, root)
					var answers []string
					for _, one := range want.Calls {
						answers = append(answers, call(one[0], one[1:]))
					}
					if listed {
						slices.SortStableFunc(want.After, func(a, b node) int { return strings.Compare(a.Path, b.Path) })
						slices.SortStableFunc(changed.After, func(a, b node) int { return strings.Compare(a.Path, b.Path) })
						if reflect.DeepEqual(changed, want) {
							t.Errorf("%q is listed and does not differ", want.Calls)
						}
						want = changed
						delete(unused, key)
					}
					if !slices.Equal(answers, want.Answers) {
						t.Errorf("%q\nanswers %q\n   want %q", want.Calls, answers, want.Answers)
					}
					after := snapshot(t, root, string(known), "")
					recorded := reclaimed(want.Calls, want.After)
					// The two sides walk a tree in different orders.
					order := func(a, b node) int { return strings.Compare(a.Path, b.Path) }
					slices.SortStableFunc(after, order)
					slices.SortStableFunc(recorded, order)
					if !reflect.DeepEqual(after, recorded) {
						got, _ := json.Marshal(after)
						expected, _ := json.Marshal(recorded)
						t.Errorf("%q\nafter %s\n want %s", want.Calls, got, expected)
					}
				}
			})
		}
		for key := range unused {
			t.Errorf("%s: listed as different and not among the rows: %s", name, key)
		}
	}
}
