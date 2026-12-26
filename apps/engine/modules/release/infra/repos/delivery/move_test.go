//go:build darwin || (linux && farol_linux_desk)

package delivery

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

func TestPlaceLocal(t *testing.T) {
	const emptyDigest = "f243c18a765ab113276bdd73d5bb5c7646608045e484acddfa0f11497dd85dc0"
	const name = "farol-update-verify-Ab1234"
	for _, scenario := range []string{"success", "foreign symlink", "existing directory", "source replaced", "ready changed", "payload changed", "wrong lease", "wrong parent"} {
		t.Run(scenario, func(t *testing.T) {
			_, disk, cmd := witnessedCopy(t)
			kept, record, err := disk.Ready(cmd.Root)
			if err != nil || kept == nil || kept.Preparation == nil {
				t.Fatalf("ready: %+v %v", kept, err)
			}
			op := *kept.Preparation
			oldDigest := op.Target.Digest
			op.Target.Digest = emptyDigest
			kept.Preparation = &op
			kept.Manifest = bytes.ReplaceAll(kept.Manifest, []byte(oldDigest), []byte(emptyDigest))
			dir := filepath.Join(cmd.Root, cmd.OperationID)
			binding, ok := slot.Bytes(op, false)
			if !ok {
				t.Fatal("binding")
			}
			if err := os.WriteFile(filepath.Join(dir, settled.Binding), binding, 0600); err != nil {
				t.Fatal(err)
			}
			copyPath := filepath.Join(dir, settled.Copy)
			if err := os.RemoveAll(copyPath); err != nil {
				t.Fatal(err)
			}
			extraction := filepath.Join(cmd.Root, "download-"+kept.ID, name)
			if err := os.MkdirAll(extraction, 0700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(extraction, verification.App)
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := disk.Look(extraction, verification.App)
			if err != nil || found == nil {
				t.Fatalf("source witness: %v", err)
			}
			kept.Staged = &found.Identity
			if _, refusal := selection.Readmit(kept.Saved(), signature.Pinned()); refusal != "" {
				t.Fatalf("fixture readmission: %s", refusal)
			}
			digest, err := disk.Keep(cmd.Root, *kept, record.Digest)
			if err != nil {
				t.Fatal(err)
			}
			started := "Sat Dec 26 12:00:00 2026"
			owner := lease.Child{PID: int64(os.Getppid()), Started: &started}
			l := lease.New(owner, kept.Handle, nil, time.Now().UnixMilli())
			if scenario == "wrong lease" {
				l.Handle += "-different"
			}
			raw, err := l.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := lease.Decode(raw); !ok {
				t.Fatal("fixture lease invalid")
			}
			if err := os.WriteFile(filepath.Join(extraction, lease.File), raw, 0600); err != nil {
				t.Fatal(err)
			}
			foreign := filepath.Join(cmd.Root, "foreign")
			switch scenario {
			case "foreign symlink":
				if err := os.Mkdir(foreign, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(foreign, "sentinel"), []byte("safe"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(foreign, copyPath); err != nil {
					t.Fatal(err)
				}
			case "existing directory":
				if err := os.Mkdir(copyPath, 0700); err != nil {
					t.Fatal(err)
				}
			case "source replaced":
				if err := os.Rename(source, source+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(source, 0700); err != nil {
					t.Fatal(err)
				}
			case "ready changed":
				digest = strings.Repeat("0", 64)
			case "payload changed":
				if err := os.WriteFile(filepath.Join(source, "changed"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "success" {
				p, e := os.Open(extraction)
				if e != nil {
					t.Fatal(e)
				}
				a, e := os.Open(source)
				if e != nil {
					t.Fatal(e)
				}
				e = tree.Held(t.Context(), p, a, verification.App, emptyDigest, func(int, string, uint64) error { return nil })
				a.Close()
				p.Close()
				if e != nil {
					t.Fatalf("fixture tree: %v", e)
				}
			}
			parentPath := dir
			if scenario == "wrong parent" {
				parentPath = extraction
			}
			parent, err := os.Open(parentPath)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err = disk.placeLocal(ctx, cmd.Root, parent, name, digest, binding, os.Getppid())
			if scenario == "success" {
				if err != nil {
					t.Fatalf("place: %v", err)
				}
				got, err := disk.Look(dir, settled.Copy)
				if err != nil || got == nil || got.Identity != found.Identity {
					t.Fatalf("destination: %+v %v", got, err)
				}
				if _, err := os.Lstat(source); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("source still present: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("unexpected placement")
			}
			if scenario == "foreign symlink" {
				data, err := os.ReadFile(filepath.Join(foreign, "sentinel"))
				if err != nil || string(data) != "safe" {
					t.Fatalf("foreign modified: %q %v", data, err)
				}
				entries, listErr := os.ReadDir(foreign)
				if listErr != nil || len(entries) != 1 || entries[0].Name() != "sentinel" {
					t.Fatalf("foreign directory changed: %v %v", entries, listErr)
				}
				if st, err := os.Lstat(copyPath); err != nil || st.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("symlink changed: %v", err)
				}
			} else if scenario == "existing directory" {
				if entries, err := os.ReadDir(copyPath); err != nil || len(entries) != 0 {
					t.Fatalf("directory changed: %v %v", entries, err)
				}
			} else if _, err := os.Lstat(copyPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("destination appeared: %v", err)
			}
			if scenario == "source replaced" {
				source += ".old"
			}
			got, err := disk.Look(filepath.Dir(source), filepath.Base(source))
			if err != nil || got == nil || got.Identity != found.Identity {
				t.Fatalf("source changed: %+v %v", got, err)
			}
		})
	}
}
