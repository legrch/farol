//go:build unix

package verification

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/verify"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

const (
	repository = "../../../../../../.."
	ownStart   = "Fri Nov 20 10:00:00 2026"
	childStart = "Fri Nov 20 10:00:01 2026"
	// wrote is what an extractor prints that did its work.
	wrote = `printf '{"appPath":"%s/Farol.app","artifactPath":"%s/artifact.json"}' "$2" "$2"` + "\n"
)

// bench is a private update root with one kept archive, and scripts in the place
// of both tools.
type bench struct {
	*Extractions
	root, handle string
	archive      download.Archive
	// children is what ps says of any other process.
	children client.ProcessObservation
	readFail error
}

func newBench(t *testing.T, archive []byte, extractor, verifier string) *bench {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{root: filepath.Join(home, "installed-updates"), children: client.ProcessObservation{Presence: client.ProcessPresent, Start: childStart}}
	if err := os.Mkdir(b.root, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := stage.New().Create(b.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(archive); err != nil {
		t.Fatal(err)
	}
	b.archive = file.Got()
	if b.handle, err = file.Keep(); err != nil {
		t.Fatal(err)
	}
	tools := Tools{Extractor: filepath.Join(home, "extractor"), Verifier: "/verifier", Node: filepath.Join(home, "node")}
	script(t, tools.Extractor, extractor)
	script(t, tools.Node, verifier)
	b.Extractions = New(stage.New(), func(context.Context) (Tools, error) { return tools, nil })
	b.digest = digestOf(t, tools.Extractor)
	b.zone = fixed(0)
	b.observe = func(_ context.Context, pid int64) (client.ProcessObservation, error) {
		if pid == int64(os.Getpid()) {
			return client.ProcessObservation{Presence: client.ProcessPresent, Start: ownStart}, b.readFail
		}
		return b.children, b.readFail
	}
	return b
}

// fixed is a machine in a zone so many hours east.
func fixed(hours int) func() ([]byte, error) {
	data := append([]byte("TZif"), make([]byte, 40)...)
	data[39], data[43] = 1, 4 // one kind of time, four bytes of names
	data = binary.BigEndian.AppendUint32(data, uint32(int32(hours*3600)))
	data = append(data, 0, 0, 'X', 'X', 'X', 0)
	return func() ([]byte, error) { return data, nil }
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
}

func digestOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sum(data)
}

// pin makes the tools those of a signed installation.
func (b *bench) pin(t *testing.T, digest func() (string, error)) {
	t.Helper()
	tools, err := b.tools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tools.Pin = digest
	b.tools = func(context.Context) (Tools, error) { return tools, nil }
}

func (b *bench) begin(t *testing.T) *extraction {
	t.Helper()
	made, err := b.Begin(t.Context(), b.root, b.handle, b.archive)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(made.Close)
	return made.(*extraction)
}

// left is the names of the extractions in the update root.
func (b *bench) left(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(b.root, lease.Prefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func expect(t *testing.T, err error, refusal selection.Refusal, unknown bool) {
	t.Helper()
	var failure *download.Failure
	if !errors.As(err, &failure) || failure.Refusal != refusal || failure.Unknown != unknown {
		t.Errorf("failure = %v (%+v), want %s, unknown %v", err, failure, refusal, unknown)
	}
}

type table struct {
	Extractor string
	Owner     struct {
		PID       int64
		Start     string
		StartedAt int64
	}
	Handle       string
	Created, Now int64
	Leases       []struct {
		Name  string
		Steps []struct {
			At        int64
			Do        string
			PID       int64
			Start     string
			StartedAt int64
		}
		Text string
	}
	Cleanups []struct {
		Name      string
		Processes map[string]string
		Entries   []struct {
			At    string
			Lease *string
			Hours int64
			Mode  string
			Link  bool
		}
		Folders              map[string]string
		Absent               bool
		Reclaimed, Unscanned []string
		Kept                 [][2]string
		Complete, Incomplete bool
	}
	Package  map[string]map[string]any
	Packages []struct {
		Name  string
		Taken bool
		Edits [][3]any
	}
}

// cases is the table of extractions. tests/unit/native-archive-pin.test.mjs
// holds the packaged extractor to the pin that it names.
func cases(t *testing.T) table {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repository, "tests/fixtures/release-extraction-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all table
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Leases) == 0 || len(all.Cleanups) == 0 || len(all.Packages) == 0 {
		t.Fatal("the table is empty")
	}
	return all
}

func TestTheExtractorIsTheOneOfTheDesktop(t *testing.T) {
	if cases(t).Extractor != extractorDigest {
		t.Fatal("two reviewed extractors")
	}
}

func set(document map[string]any, keys []any, value any) {
	for _, key := range keys[:len(keys)-1] {
		document = document[key.(string)].(map[string]any)
	}
	document[keys[len(keys)-1].(string)] = value
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Every way a version, a build, a digest or a signature state can differ from the
// release is a row of the table.
func TestPackagesAreJudgedAsTheDesktopDoes(t *testing.T) {
	for index, row := range cases(t).Packages {
		t.Run(row.Name, func(t *testing.T) {
			documents := cases(t).Package
			edit := func(build bool) {
				for _, change := range cases(t).Packages[index].Edits {
					if name := change[0].(string); (name == "build") == build {
						set(documents[name], change[1].([]any), change[2])
					}
				}
			}
			edit(false)
			core := encode(t, documents["core"])
			documents["build"]["core"] = documents["core"]
			set(documents["build"], []any{"entrySha256", "core-artifact.json"}, sum(core))
			edit(true)
			tree := t.TempDir()
			write(t, filepath.Join(tree, "package/artifact.json"), encode(t, documents["artifact"]))
			write(t, filepath.Join(tree, "package/Farol.app/Contents/Resources/app/build-manifest.json"), encode(t, documents["build"]))
			write(t, filepath.Join(tree, "package/Farol.app/Contents/Resources/app/core-artifact.json"), core)
			write(t, filepath.Join(tree, "measured"), encode(t, documents["measured"]))
			b := newBench(t, []byte("archive"), `cp -R '`+tree+`/package/.' "$2" && `+wrote, `cat '`+tree+`/measured'`)
			var m selection.Manifest
			if err := json.Unmarshal(encode(t, documents["manifest"]), &m); err != nil {
				t.Fatal(err)
			}
			m.ArchiveSize, m.ArchiveSha256 = b.archive.Size, b.archive.SHA256
			result, err := verify.New(b.Extractions).Verify(t.Context(), verify.VerifyCommand{Root: b.root, Handle: b.handle, Manifest: m})
			if !row.Taken {
				expect(t, err, selection.PackageMismatch, false)
				if left := b.left(t); len(left) != 0 {
					t.Errorf("a refused package left %v", left)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if left := b.left(t); len(left) != 1 || result.App != filepath.Join(left[0], "Farol.app") {
				t.Fatalf("the package is %s, the folder has %v", result.App, left)
			}
			// Verify already closed the archive. The next restart step must
			// still see this bundle, including for the package with no engine.
			if !result.Package.SameBundle() {
				t.Fatal("the archive close released the admitted directory")
			}
			pin, err := result.Package.PinArchive(t.Context())
			if err != nil || !pin.Unchanged() {
				t.Fatalf("cannot pin retained archive: %v", err)
			}
			if err := os.Rename(b.handle, b.handle+".kept"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.handle, []byte("archive"), 0600); err != nil {
				t.Fatal(err)
			}
			if pin.Unchanged() {
				t.Fatal("replacement inherited archive proof")
			}
			pin.Close()
			if other, err := result.Package.PinArchive(t.Context()); err == nil {
				other.Close()
				t.Fatal("verified a different archive")
			}
			if err := os.Rename(result.App, result.App+".kept"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(result.App, 0o755); err != nil {
				t.Fatal(err)
			}
			if result.Package.SameBundle() {
				t.Fatal("the new folder inherited the verdict")
			}
			if err := result.Package.Remove(); err != nil || len(b.left(t)) != 0 {
				t.Fatalf("a package that is given up: %v, left %v", err, b.left(t))
			}
		})
	}
}

func TestBeginMakesNoFolderWhenItRefuses(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*testing.T, *bench)
		want   selection.Refusal
	}{
		"the tools are refused": {func(_ *testing.T, b *bench) {
			b.tools = func(context.Context) (Tools, error) { return Tools{}, errors.New("refused") }
		}, selection.PackageMismatch},
		"the tools changed": {func(t *testing.T, b *bench) {
			tools, err := b.tools(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			tools.Recheck = func(context.Context) error { return errors.New("changed") }
			b.tools = func(context.Context) (Tools, error) { return tools, nil }
		}, selection.PackageMismatch},
		"another extractor": {func(_ *testing.T, b *bench) { b.digest = extractorDigest }, selection.PackageMismatch},
		"another extractor than the installation says": {func(t *testing.T, b *bench) {
			b.pin(t, func() (string, error) { return strings.Repeat("0", 64), nil })
		}, selection.PackageMismatch},
		"the installation does not say which extractor": {func(t *testing.T, b *bench) {
			b.pin(t, func() (string, error) { return "", errFile })
		}, selection.PackageMismatch},
		"another archive": {func(_ *testing.T, b *bench) { b.archive.SHA256 = strings.Repeat("0", 64) }, selection.PackageMismatch},
		"no kept archive": {func(_ *testing.T, b *bench) { b.handle += ".x" }, selection.PackageMismatch},
		"no own start":    {func(_ *testing.T, b *bench) { b.readFail = errors.New("ps unavailable") }, selection.PackageMismatch},
		"others can enter": {func(t *testing.T, b *bench) {
			if err := os.Chmod(b.root, 0o755); err != nil {
				t.Fatal(err)
			}
		}, selection.PackageMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), wrote, "")
			row.change(t, b)
			_, err := b.Begin(t.Context(), b.root, b.handle, b.archive)
			expect(t, err, row.want, false)
			if left := b.left(t); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// In a signed installation the extractor is the one that its own build manifest
// names, whatever the reviewed one was before it was signed.
func TestTheExtractorOfASignedInstallation(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	own := b.digest
	b.digest = extractorDigest
	b.pin(t, func() (string, error) { return own, nil })
	b.begin(t)
}

func TestACancelledCallerIsNotToldThatThePackageIsWrong(t *testing.T) {
	for name, change := range map[string]func(*bench, context.CancelFunc){
		"before": func(_ *bench, cancel context.CancelFunc) { cancel() },
		"while the tools are looked at": func(b *bench, cancel context.CancelFunc) {
			b.tools = func(ctx context.Context) (Tools, error) {
				cancel()
				return Tools{}, ctx.Err()
			}
		},
		"after the owner is identified before opening the archive": func(b *bench, cancel context.CancelFunc) {
			b.observe = func(context.Context, int64) (client.ProcessObservation, error) {
				cancel()
				return client.ProcessObservation{Presence: client.ProcessPresent, Start: ownStart}, nil
			}
		},
		"while its own start is read": func(b *bench, cancel context.CancelFunc) {
			b.observe = func(context.Context, int64) (client.ProcessObservation, error) {
				cancel()
				return client.ProcessObservation{}, errors.New("ps was stopped")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), wrote, "")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			change(b, cancel)
			_, err := b.Begin(ctx, b.root, b.handle, b.archive)
			expect(t, err, selection.Interrupted, false)
			if left := b.left(t); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

func TestBeginToleratesOneExtractionOfAnEndedProcess(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	b.begin(t)
	b.begin(t)
	_, err := b.Begin(t.Context(), b.root, b.handle, b.archive)
	expect(t, err, selection.StageUnavailable, false)
	if left := b.left(t); len(left) != 2 {
		t.Errorf("left %v", left)
	}
}

func TestNoRoomForTheLeaseOrTheExtractor(t *testing.T) {
	for skip, name := range []string{"the lease", "the extractor"} {
		b := newBench(t, []byte("archive"), wrote, "")
		count := 0
		b.system.write = func(f *os.File, p []byte) (int, error) {
			if count++; count > skip {
				return 0, unix.ENOSPC
			}
			return f.Write(p)
		}
		_, err := b.Begin(t.Context(), b.root, b.handle, b.archive)
		expect(t, err, selection.DiskFull, false)
		if left := b.left(t); len(left) != 0 {
			t.Errorf("no room for %s left %v", name, left)
		}
	}
}

// member is one entry of an archive made to be refused.
type member struct {
	name, data string
	mode       os.FileMode
	size       uint64
}

func packed(t *testing.T, members ...member) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, m := range members {
		header := &zip.FileHeader{Name: m.name, Method: zip.Store}
		if m.mode != 0 {
			header.SetMode(m.mode)
		}
		create := archive.CreateHeader
		if m.size != 0 {
			var data bytes.Buffer
			deflate, err := flate.NewWriter(&data, flate.BestSpeed)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := deflate.Write([]byte(m.data)); err != nil {
				t.Fatal(err)
			}
			if err := deflate.Close(); err != nil {
				t.Fatal(err)
			}
			// The checksum is right, so that nothing but the size is wrong.
			header.CRC32 = crc32.ChecksumIEEE([]byte(m.data))
			m.data = data.String()
			header.Method, header.UncompressedSize64, header.CompressedSize64 = zip.Deflate, m.size, uint64(data.Len())
			create = archive.CreateRaw
		}
		w, err := create(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(m.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// The real extractor, built from its reviewed source, is run as it is in use.
func TestTheRealExtractorUnpacksOnlyAWellFormedArchive(t *testing.T) {
	built := filepath.Join(t.TempDir(), "extractor")
	build := exec.Command("go", "build", "-o", built, "./cmd/update-archive")
	build.Dir = filepath.Join(repository, "resources/native/go")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	base := []member{{name: "artifact.json", data: "{}"}, {name: "Farol.app/Contents/Info.plist", data: "plist"}}
	run := func(t *testing.T, members []member) (*bench, *extraction, []byte, error) {
		b := newBench(t, packed(t, members...), "", "")
		tools, err := b.tools(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tools.Extractor = built
		b.tools = func(context.Context) (Tools, error) { return tools, nil }
		b.digest = digestOf(t, built)
		x := b.begin(t)
		out, err := x.Extract(t.Context())
		return b, x, out, err
	}
	t.Run("well formed", func(t *testing.T) {
		_, x, out, err := run(t, base)
		if err != nil {
			t.Fatal(err)
		}
		var paths struct{ AppPath, ArtifactPath string }
		if err := json.Unmarshal(out, &paths); err != nil || paths.AppPath != x.path+"/Farol.app" || paths.ArtifactPath != x.path+"/artifact.json" {
			t.Fatalf("%s %v", out, err)
		}
		modes := map[string]os.FileMode{}
		entries, err := os.ReadDir(x.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			modes[entry.Name()] = info.Mode().Perm()
		}
		if names := slices.Sorted(maps.Keys(modes)); !slices.Equal(names, []string{extractorCopy, "Farol.app", "artifact.json", lease.File}) || modes[lease.File] != 0o600 || modes[extractorCopy] != 0o700 {
			t.Fatalf("the folder holds %v", modes)
		}
		if err := x.Remove(); err != nil {
			t.Fatal(err)
		}
	})
	for name, bad := range map[string]member{
		"a link out of the package": {name: "Farol.app/link", data: "../../outside", mode: os.ModeSymlink | 0o777},
		"an absolute link":          {name: "Farol.app/link", data: "/outside", mode: os.ModeSymlink | 0o777},
		"a device":                  {name: "Farol.app/device", mode: os.ModeDevice | os.ModeCharDevice | 0o600},
		"a pipe":                    {name: "Farol.app/pipe", mode: os.ModeNamedPipe | 0o600},
		"an absolute path":          {name: "/outside", data: "x"},
		"a parent path":             {name: "Farol.app/../../outside", data: "x"},
		"a repeated name":           {name: "artifact.json", data: "{}"},
		"a name in other letters":   {name: "Farol.app/Contents/info.PLIST", data: "x"},
		"a size too small":          {name: "Farol.app/file", data: "more than it says", size: 3},
		"a size too large":          {name: "Farol.app/file", data: "less than it says", size: 40},
	} {
		t.Run(name, func(t *testing.T) {
			b, x, _, err := run(t, append(slices.Clone(base), bad))
			expect(t, err, selection.PackageMismatch, false)
			for _, name := range []string{"artifact.json", "Farol.app"} {
				if _, err := os.Lstat(filepath.Join(x.path, name)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s is there: %v", name, err)
				}
			}
			if err := x.Remove(); err != nil || len(b.left(t)) != 0 {
				t.Errorf("%v, left %v", err, b.left(t))
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(b.root), "outside")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("something was written outside: %v", err)
			}
		})
	}
}
