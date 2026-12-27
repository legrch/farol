//go:build darwin || linux

package preservation

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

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
