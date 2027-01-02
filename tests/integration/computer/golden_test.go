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
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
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
			nodes = append(nodes, node{
				Path: normal(at, known),
				Link: &link,
			})
		case info.IsDir():
			nodes = append(nodes, node{
				Path: normal(at, known),
				Dir:  &permissions,
			})
			nodes = append(nodes, snapshot(t, root, known, at)...)
		default:
			raw, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			text := normal(string(raw), known)
			nodes = append(nodes, node{
				Path: normal(at, known),
				File: &text,
				Mode: permissions,
			})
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
	case strings.HasSuffix(name, "_UNAVAILABLE"), strings.HasSuffix(name, "_UNCONFIRMED"):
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

func fenceOwner(t *testing.T, root string) owner {
	ctx := context.Background()
	open := func() *fencecap.Capability {
		store, err := fencerepo.New(root)
		if err != nil {
			t.Fatal(err)
		}
		return fencecap.New(store, time.Now)
	}
	current := open()
	var held repoport.FenceLock
	return func(method string, args []string) string {
		first := argument(args, 0)
		switch method {
		case "admit", "hold":
			result, err := current.Admit(ctx, nil)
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
			return said(current.Raise(ctx, fence.Operation{
				ID:   first,
				Task: argument(args, 1),
			}), "done")
		case "lower":
			return said(current.Lower(ctx, first), "done")
		case "release":
			return said(current.Release(ctx, first), "done")
		case "reconcile":
			var unresolved []fence.Operation
			for _, pair := range args {
				id, task, _ := strings.Cut(pair, "/")
				unresolved = append(unresolved, fence.Operation{
					ID:   id,
					Task: task,
				})
			}
			return said(current.Reconcile(ctx, unresolved), "done")
		case "archive":
			interrupted, err := current.Preserve(ctx)
			return said(err, strconv.FormatBool(err == nil && interrupted))
		case "restart":
			current = open()
			return "done"
		}
		t.Fatalf("unknown call %s", method)
		return ""
	}
}

var errAdmission = errors.New("FRESH_ADMISSION_FAILED")

func lifecycleOwner(t *testing.T, root string) owner {
	ctx := context.Background()
	open := func() *lifecyclecap.Capability {
		history, err := fencerepo.New(root)
		if err != nil {
			t.Fatal(err)
		}
		store, err := lifecyclerepo.New(root)
		if err != nil {
			t.Fatal(err)
		}
		current, err := lifecyclecap.New(store, fencecap.New(history, time.Now))
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	current := open()
	// The revision a desktop that is up to date carries. It reads no marker.
	seen := func() connector.StartRevision {
		now, err := current.Revision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	var member *lifecyclesvc.Service
	// A refused wait ends here. It is wide enough that a slow machine does not
	// end a call that succeeds.
	const short = 100 * time.Millisecond
	return func(method string, args []string) string {
		first := argument(args, 0)
		bounded, cancel := context.WithTimeout(ctx, short)
		defer cancel()
		switch method {
		case "prepare":
			return said(current.Prepare(ctx, capabilityport.LifecyclePrepareParams{
				Digest: first,
				Seen:   seen(),
			}), "done")
		case "join":
			joining := lifecyclesvc.New(lifecyclesvc.Deps{
				Gate: &sync.Mutex{},
				Root: current,
			})
			err := joining.AdmitMember(ctx, lifecyclesvc.AdmitMemberCommand{Digest: first})
			if err == nil {
				member = joining
			}
			return said(err, "done")
		case "leave":
			if member == nil {
				return "done"
			}
			err := member.DepartMember(ctx, lifecyclesvc.DepartMemberCommand{EffectsUnresolved: first == "unresolved"})
			return said(err, "done")
		case "stop":
			_, err := current.BeginStop(ctx)
			return said(err, "done")
		case "wait":
			return said(current.WaitForStop(bounded), "done")
		case "confirm":
			return said(current.ConfirmStop(bounded, seen()), "done")
		case "observe":
			result, err := current.Observe(ctx)
			if err != nil {
				return code(err)
			}
			return "stopping=" + strconv.FormatBool(result.Stopping) + " unconfirmed=" + strconv.FormatBool(result.Unconfirmed)
		case "proof":
			proof := current.ConfirmedStop(ctx, seen())
			if proof == nil {
				return "none"
			}
			return "stop=" + proof.StopRevision + " preparation=" + proof.PreparationRevision
		case "fresh":
			// The fresh start also takes the fence, so it is bounded more widely.
			waiting, over := context.WithTimeout(ctx, 200*time.Millisecond)
			defer over()
			err := current.Begin(waiting, true, false, func(context.Context) error {
				if first == "fail" {
					return errAdmission
				}
				return nil
			}, nil)
			// A failure after a revocation is classified, never renamed.
			if errors.Is(err, errAdmission) {
				return errAdmission.Error()
			}
			return said(err, "done")
		case "notice":
			result, err := current.Observe(ctx)
			return said(err, strconv.FormatBool(err == nil && result.Interrupted))
		case "restart":
			current = open()
			return "done"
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
		"fence":     fenceOwner,
		"lifecycle": lifecycleOwner,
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
