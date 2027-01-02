//go:build darwin || linux

package tunnel

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestBundleRechecksTheResourcesOfTheRunningEngine(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	contents := filepath.Join(root, "Contents")
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(contents, "Resources", "app")
	backend := filepath.Join(app, "farol-backend")
	runtime := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	development := filepath.Join(contents, "Frameworks", "Farol Dev.app", "Contents", "MacOS", "Electron")
	entry := filepath.Join(app, "main.cjs")
	for _, path := range []string{backend, runtime, development, entry} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(contents, "Frameworks", "Alias.app")
	if err := os.Symlink(filepath.Join(contents, "Frameworks", "Farol Dev.app"), alias); err != nil {
		t.Fatal(err)
	}
	check := NewBundle(backend)
	for _, run := range []string{backend, runtime, development} {
		if err := check.Verify(t.Context(), clientport.VerifyBundleParams{
			Directory:  app,
			Executable: run,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: filepath.Join(alias, "Contents", "MacOS", "Electron"),
	}) == nil {
		t.Fatal("accepted a runtime behind a link")
	}
	if check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: entry,
	}) == nil || check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  contents,
		Executable: runtime,
	}) == nil {
		t.Fatal("accepted other resources")
	}
	// Opening the app marks its folder, which changes no resource.
	for _, folder := range []string{root, contents, app} {
		if err := os.Chtimes(folder, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: runtime,
	}); err != nil {
		t.Fatal("a marked folder", err)
	}
	inside := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "extra")
	for name, extra := range map[string]struct {
		path   string
		change func(string) error
	}{
		"added file":              {filepath.Join(app, "extra"), func(path string) error { return os.WriteFile(path, nil, 0600) }},
		"added folder":            {filepath.Join(app, "extra"), func(path string) error { return os.Mkdir(path, 0700) }},
		"added file of a runtime": {inside, func(path string) error { return os.WriteFile(path, nil, 0600) }},
		"added link of a runtime": {inside, func(path string) error { return os.Symlink("MacOS", path) }},
	} {
		t.Run(name, func(t *testing.T) {
			path, change := extra.path, extra.change
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if check.Verify(t.Context(), clientport.VerifyBundleParams{
				Directory:  app,
				Executable: runtime,
			}) == nil {
				t.Error("accepted", name)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: runtime,
	}) == nil {
		t.Fatal("accepted a removed link")
	}
	library := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "library")
	if err := os.WriteFile(library, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	check = NewBundle(backend)
	if err := os.WriteFile(library, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: runtime,
	}) == nil {
		t.Fatal("accepted a changed library of the runtime")
	}
	check = NewBundle(backend)
	if err := check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: runtime,
	}); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(entry, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	if check.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: runtime,
	}) == nil {
		t.Fatal("changed entry")
	}
	fresh := NewBundle(backend)
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if fresh.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: backend,
	}) == nil {
		t.Fatal("accepted a removed file")
	}
	fresh = NewBundle(backend)
	if err := fresh.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: backend,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(contents, contents+".moved"); err != nil {
		t.Fatal(err)
	}
	if fresh.Verify(t.Context(), clientport.VerifyBundleParams{
		Directory:  app,
		Executable: backend,
	}) == nil {
		t.Fatal("missing app")
	}
}

func TestOutsideABundleThereAreNoResourcesToRecheck(t *testing.T) {
	b := NewBundle("/work/backend")
	if err := b.Verify(t.Context(), clientport.VerifyBundleParams{}); err != nil {
		t.Fatal(err)
	}
	if err := NewBundle("").Verify(t.Context(), clientport.VerifyBundleParams{}); err != errBundle {
		t.Fatal("missing program", err)
	}
}
