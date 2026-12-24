package install

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadManifest(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "farol-release.json")
	data := []byte(`{"schema":"x"}` + "\n")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := (Files{}).ReadManifest(file); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("manifest = %q, %v", got, err)
	}
	limit := filepath.Join(root, "limit.json")
	if err := os.WriteFile(limit, bytes.Repeat([]byte(" "), 65536), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Files{}).ReadManifest(limit); err != nil {
		t.Fatalf("manifest at the bound refused: %v", err)
	}
	large := filepath.Join(root, "large.json")
	if err := os.WriteFile(large, bytes.Repeat([]byte(" "), 65537), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{large, link, root, filepath.Join(root, "missing.json")} {
		if _, err := (Files{}).ReadManifest(path); code(err) != "INSTALL_MANIFEST_INVALID" {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

func TestStagedBuild(t *testing.T) {
	stage := func(t *testing.T) (string, string) {
		t.Helper()
		stage := t.TempDir()
		dir := filepath.Join(stage, "Contents", "Resources", "app")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		return stage, filepath.Join(dir, "build-identity.json")
	}
	data := []byte(`{"version":"0.5.20"}`)
	path, file := stage(t)
	if _, ok := (Files{}).StagedBuild(path); ok {
		t.Fatal("missing build identity read")
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, ok := (Files{}).StagedBuild(path); !ok || !bytes.Equal(got, data) {
		t.Fatalf("build identity = %q, %t", got, ok)
	}
	linked, linkedFile := stage(t)
	if err := os.Symlink(file, linkedFile); err != nil {
		t.Fatal(err)
	}
	if _, ok := (Files{}).StagedBuild(linked); ok {
		t.Fatal("linked build identity read")
	}
	large, largeFile := stage(t)
	if err := os.WriteFile(largeFile, bytes.Repeat([]byte(" "), 65537), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := (Files{}).StagedBuild(large); ok {
		t.Fatal("oversized build identity read")
	}
	directory, directoryFile := stage(t)
	if err := os.Mkdir(directoryFile, 0700); err != nil {
		t.Fatal(err)
	}
	if _, ok := (Files{}).StagedBuild(directory); ok {
		t.Fatal("directory read as build identity")
	}
}
