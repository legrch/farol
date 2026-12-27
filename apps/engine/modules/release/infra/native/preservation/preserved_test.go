//go:build darwin || linux

package preservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func TestCheckInventory(t *testing.T) {
	for _, scenario := range []string{"unchanged", "profile", "application", "receipt", "extra", "symlink", "canceled", "closed parent"} {
		t.Run(scenario, func(t *testing.T) {
			req, _ := captureFixture(t)
			pair, err := Capture(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			alias := *pair
			if err := pair.VerifySaved(t.Context()); err != nil {
				t.Fatal(err)
			}
			pair.state.request.Observe = func(context.Context) (updater.Closure, error) {
				t.Fatal("inventory triggered a live observation")
				return updater.Closure{}, nil
			}
			root := pair.Root()
			before, err := os.Lstat(root)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			state := filepath.Join(root, profileName, "farol-state")
			var path string
			switch scenario {
			case "unchanged":
				if err := req.Application.Close(); err != nil {
					t.Fatal(err)
				}
				if err := pair.CheckInventory(ctx); err != nil {
					t.Fatal(err)
				}
				if err := alias.CheckInventory(ctx); err != nil {
					t.Fatal(err)
				}
				return
			case "application":
				path = filepath.Join(root, appName, "Contents", "run")
			case "profile":
				path = filepath.Join(state, "config.json")
			case "receipt":
				path = filepath.Join(root, receiptName)
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "extra":
				path = filepath.Join(state, "unrelated")
			case "symlink":
				path = filepath.Join(req.Parent.Name(), "unrelated")
				if err := os.Symlink(path, filepath.Join(state, "link")); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "closed parent":
				if err := req.Parent.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if path != "" {
				if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			after, err := os.Lstat(root)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("fixture replaced wrapper")
			}
			if err := pair.CheckInventory(ctx); err == nil || (scenario == "canceled" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("unexpected inventory result: %v", err)
			}
			if !alias.state.refused.Load() || alias.CheckInventory(t.Context()) == nil {
				t.Fatal("alias survived inventory rejection")
			}
			if path != "" {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != "unrelated" {
					t.Fatal("changed unknown data")
				}
			}
		})
	}
}

func TestHoldsRoot(t *testing.T) {
	for _, scenario := range []string{"reopened parent", "wrong leaf", "closed parent", "replaced parent", "changed mode", "copy", "symlink", "busy"} {
		t.Run(scenario, func(t *testing.T) {
			req, _ := captureFixture(t)
			pair, err := Capture(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			root := pair.Root()
			parent, name := req.Parent, filepath.Base(root)
			if !pair.HoldsRoot(parent, name) {
				t.Fatal("lost original wrapper")
			}
			alias := *pair
			sentinel := filepath.Join(parent.Name(), "unrelated")
			if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := pair.VerifySaved(t.Context()); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "reopened parent":
				parent, err = os.Open(parent.Name())
				if err != nil {
					t.Fatal(err)
				}
				defer parent.Close()
			case "wrong leaf":
				name = "./" + name
			case "closed parent":
				if err := parent.Close(); err != nil {
					t.Fatal(err)
				}
			case "replaced parent":
				if err := os.Rename(parent.Name(), parent.Name()+".old"); err != nil {
					t.Fatal(err)
				}
				sentinel = filepath.Join(parent.Name()+".old", "unrelated")
				if err := os.Mkdir(parent.Name(), 0700); err != nil {
					t.Fatal(err)
				}
			case "changed mode":
				if err := parent.Chmod(0755); err != nil {
					t.Fatal(err)
				}
			case "copy", "symlink":
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				if scenario == "copy" {
					if err := os.CopyFS(root, os.DirFS(root+".old")); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(root, 0700); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Symlink(root+".old", root); err != nil {
					t.Fatal(err)
				}
			case "busy":
				pair.state.busy.Store(true)
			}
			if pair.HoldsRoot(parent, name) {
				t.Fatal("accepted invalid ownership")
			}
			if scenario == "busy" {
				pair.state.busy.Store(false)
			}
			if alias.HoldsRoot(req.Parent, filepath.Base(root)) {
				t.Fatal("alias survived rejected observation")
			}
			if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep" {
				t.Fatal("unrelated file changed")
			}
		})
	}
}

func TestPreservedRejectsChangedLockAndLateRecord(t *testing.T) {
	for _, name := range []string{"closed descriptor", "changed mutation", "other directory", "late receipt", "wrong proof"} {
		t.Run(name, func(t *testing.T) {
			req, profile := captureFixture(t)
			if name == "other directory" {
				dir := filepath.Join(profile, "other")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				h, err := os.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer h.Close()
				req.Mutation = h
				if got, err := Capture(t.Context(), req); err == nil || got != nil {
					t.Fatal("hid a different directory")
				}
				return
			}
			var path string
			count := 0
			req.Observe = func(ctx context.Context) (updater.Closure, error) {
				proof := req.Proof
				if path != "" {
					count++
					if count == 2 && name == "late receipt" {
						if err := os.Chmod(path, 0600); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if name == "wrong proof" {
						proof.Desktop.PID++
					}
				}
				return proof, nil
			}
			pair, err := Capture(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			other := *pair
			path = filepath.Join(pair.Root(), receiptName)
			switch name {
			case "closed descriptor":
				if err := req.Mutation.Close(); err != nil {
					t.Fatal(err)
				}
			case "changed mutation":
				if err := os.WriteFile(filepath.Join(req.Mutation.Name(), "child"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := pair.Verify(t.Context()); err == nil {
				t.Fatal("accepted changed evidence")
			}
			if name == "late receipt" && count < 2 {
				t.Fatal("did not reach second observation")
			}
			path = ""
			if err := other.Verify(t.Context()); err == nil {
				t.Fatal("aliased verifier remained usable")
			}
		})
	}
}

// This fixture verifies saved evidence; it does not confirm an installation.
func TestVerifySaved(t *testing.T) {
	for _, scenario := range []string{"original rejects swap", "saved accepts swap", "parent", "profile", "receipt", "backup", "observation", "mutation"} {
		t.Run(scenario, func(t *testing.T) {
			req, profile := captureFixture(t)
			pair, err := Capture(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			alias := *pair
			app := req.Application.Name()
			if err := os.Rename(app, app+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(app, 0755); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "original rejects swap":
				if pair.Verify(t.Context()) == nil {
					t.Fatal("Verify accepted replaced application")
				}
				if alias.VerifySaved(t.Context()) == nil {
					t.Fatal("failure did not revoke alias")
				}
				return
			case "saved accepts swap":
				if err := req.Application.Close(); err != nil {
					t.Fatal(err)
				}
				if err := pair.VerifySaved(t.Context()); err != nil {
					t.Fatalf("saved evidence rejected: %v", err)
				}
				return
			case "parent":
				dir := req.Applications.Name()
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dir, 0755); err != nil {
					t.Fatal(err)
				}
			case "profile":
				if err := os.Rename(profile, profile+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(profile, 0700); err != nil {
					t.Fatal(err)
				}
			case "receipt":
				path := filepath.Join(pair.Root(), receiptName)
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "backup":
				path := filepath.Join(pair.Root(), "profile", "farol-state", "config.json")
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "observation":
				changed := req.Proof
				changed.Desktop.PID++
				pair.state.request.Observe = func(context.Context) (updater.Closure, error) { return changed, nil }
			case "mutation":
				if err := os.WriteFile(filepath.Join(req.Mutation.Name(), "changed"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if pair.VerifySaved(t.Context()) == nil {
				t.Fatal("accepted changed evidence")
			}
			if alias.VerifySaved(t.Context()) == nil {
				t.Fatal("failure did not revoke alias")
			}
		})
	}
}
