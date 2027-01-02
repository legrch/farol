//go:build darwin || linux

package session

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/tests/support/retained"
)

func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// root is a private directory, as the store's parent is.
func root(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	check(t, os.Chmod(directory, 0o700))
	return directory
}

// put leaves a file exactly as a test wants it, whatever the umask.
func put(t *testing.T, path string, data string, mode os.FileMode) {
	t.Helper()
	check(t, os.WriteFile(path, []byte(data), 0o600))
	check(t, os.Chmod(path, mode))
}

func listed(t *testing.T, directory string) []string {
	t.Helper()
	var names []string
	for _, entry := range must(os.ReadDir(directory))(t) {
		names = append(names, entry.Name())
	}
	return names
}

// ---- files the store will not trust -----------------------------------------

// arrange leaves a record file the way a row names, as the TypeScript test does.
func arrange(t *testing.T, file, text, shape string) {
	t.Helper()
	beside := filepath.Join(filepath.Dir(file), "beside")
	temporary := func(name string) string {
		return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+".tmp-"+name)
	}
	check(t, os.RemoveAll(file))
	switch shape {
	case "absent":
		return
	case "directory":
		check(t, os.Mkdir(file, 0o700))
		return
	case "symlink", "dangling":
		if shape == "symlink" {
			put(t, beside, text, 0o600)
		}
		check(t, os.Symlink(beside, file))
		return
	}
	written := map[string]string{
		"empty":   "",
		"corrupt": "{",
		"bom":     "\ufeff" + text,
	}
	content, ok := written[shape]
	if !ok {
		content = text
	}
	mode, ok := map[string]os.FileMode{
		"readonly":   0o400,
		"executable": 0o700,
		"group":      0o640,
		"world":      0o604,
	}[shape]
	if !ok {
		mode = 0o600
	}
	put(t, file, content, mode)
	switch shape {
	case "linked":
		check(t, os.Link(file, beside))
	case "twice":
		check(t, os.Link(file, temporary("0011223344556677")))
	case "leftover":
		check(t, os.Link(file, temporary("0011223344556677")))
		put(t, temporary("8899aabbccddeeff"), "other", 0o600)
	case "stray":
		check(t, os.Link(file, beside))
		put(t, temporary("8899aabbccddeeff"), "other", 0o600)
	case "thrice":
		check(t, os.Link(file, temporary("0011223344556677")))
		check(t, os.Link(file, beside))
	}
}

func TestFileRows(t *testing.T) {
	record := retained.Rows(t, "record")
	text := map[string]string{}
	for _, row := range retained.Section(t, record, "writes") {
		if kind := retained.Text(row["kind"]); text[kind] == "" {
			text[kind] = retained.Text(row["record"])
		}
	}
	// The original has no writer: its record is laid from the tree's input.
	text["source"] = string(retained.Original(retained.LooseOriginal(retained.Parsed(t, retained.Section(t, retained.Rows(t, "tree"), "inputs")[0]["source"]))))
	for _, row := range retained.Section(t, retained.Rows(t, "file"), "files") {
		kind, shape := retained.Text(row["kind"]), retained.Text(row["shape"])
		t.Run(kind+"-"+shape, func(t *testing.T) {
			file := filepath.Join(root(t), "record.json")
			if kind == "session" {
				file = filepath.Join(filepath.Dir(file), "session.json")
			}
			limits := Defaults()
			size := map[string]int{
				"exact": len(text[kind]),
				"over":  len(text[kind]) - 1,
			}[shape]
			if size != 0 {
				limits.Session, limits.Original = size, size
			}
			class := limits.SessionClass()
			if kind == "source" {
				class = limits.OriginalClass()
			}
			arrange(t, file, text[kind], shape)
			stored, found, err := Disk{}.Read(file, class)
			verdict := "absent"
			switch {
			case errors.Is(err, unix.ELOOP):
				verdict = "ELOOP"
			case err != nil:
				verdict = err.Error()
			case found:
				verdict = "read"
				if string(stored.Data) != text[kind] || string(session.Encode(stored.Value))+"\n" != text[kind] {
					t.Errorf("read %q", stored.Data)
				}
			}
			if verdict != retained.Text(row["verdict"]) {
				t.Errorf("%s want %s", verdict, row["verdict"])
			}
			left := []string{}
			for _, name := range listed(t, filepath.Dir(file)) {
				if strings.HasPrefix(name, ".") || name == "beside" {
					left = append(left, strings.Replace(name, filepath.Base(file), "record", 1))
				}
			}
			var want []string
			for _, name := range row["left"].([]any) {
				want = append(want, retained.Text(name))
			}
			if !slices.Equal(left, want) {
				t.Errorf("left %v want %v", left, want)
			}
		})
	}
}

func TestReadRefusesAPipeAndAPathThroughAFile(t *testing.T) {
	directory := root(t)
	pipe := filepath.Join(directory, "session.json")
	check(t, unix.Mkfifo(pipe, 0o600))
	class := Defaults().SessionClass()
	if _, _, err := (Disk{}).Read(pipe, class); err == nil || err.Error() != "CONTEXT_STATE_UNSAFE" {
		t.Errorf("pipe: %v", err)
	}
	if _, found, err := (Disk{}).Read(filepath.Join(pipe, "session.json"), class); found || !errors.Is(err, unix.ENOTDIR) {
		t.Errorf("through a file: %v %v", found, err)
	}
	// A create-only record follows the directory's link count, which decides
	// the code but never lets it be read.
	sealed := filepath.Join(directory, "record.json")
	check(t, os.Mkdir(sealed, 0o700))
	if _, found, err := (Disk{}).Read(sealed, Defaults().OriginalClass()); found || err == nil {
		t.Errorf("directory: %v %v", found, err)
	}
	if _, found, err := (Disk{}).Read(filepath.Join(directory, "none", "session.json"), class); found || err != nil {
		t.Errorf("missing directory: %v %v", found, err)
	}
}

// A sealed record with its temporary still linked is completed by the read,
// and the read is refused when the completion cannot be made durable.
func TestFinishingAPublicationSyncsTheDirectory(t *testing.T) {
	file := filepath.Join(root(t), "record.json")
	class := Defaults().OriginalClass()
	arrange(t, file, "{}\n", "twice")
	fault := errors.New("no sync")
	synced := 0
	disk := Disk{around: func(step string, do func() error) error {
		synced++
		if step != "directory" {
			t.Errorf("step %s", step)
		}
		return fault
	}}
	if _, _, err := disk.Read(file, class); !errors.Is(err, fault) || synced != 1 {
		t.Errorf("%v after %d syncs", err, synced)
	}
	// The temporary is gone, so the next read is an ordinary one.
	if _, found, err := disk.Read(file, class); !found || err != nil || synced != 1 {
		t.Errorf("%v %v %d", found, err, synced)
	}
}

// A second name is finished only for the store's own private temporary.
func TestFinishingRefusesWhatItCannotComplete(t *testing.T) {
	class := Defaults().OriginalClass()
	incomplete := class.Code + "_PUBLICATION_INCOMPLETE"
	file := filepath.Join(root(t), "record.json")
	arrange(t, file, "{}\n", "twice")
	check(t, os.Chmod(file, 0o640))
	if _, _, err := (Disk{}).Read(file, class); err == nil || err.Error() != incomplete {
		t.Errorf("shared mode: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write and list any directory")
	}
	directory := filepath.Dir(file)
	defer func() { check(t, os.Chmod(directory, 0o700)) }()
	check(t, os.Chmod(file, 0o600))
	for _, mode := range []os.FileMode{0o500, 0o300} {
		check(t, os.Chmod(directory, mode))
		if _, found, err := (Disk{}).Read(file, class); found || !errors.Is(err, fs.ErrPermission) {
			t.Errorf("directory %v: %v %v", mode, found, err)
		}
	}
}

// Readers and the writer may all try to remove the same temporary.
func TestReadersFinishOnePublicationTogether(t *testing.T) {
	class := Defaults().OriginalClass()
	for range 20 {
		file := filepath.Join(root(t), "record.json")
		var group sync.WaitGroup
		read := func() {
			defer group.Done()
			if stored, found, err := (Disk{}).Read(file, class); err != nil || (found && string(stored.Data) != "{}\n") {
				t.Errorf("%v %v %q", found, err, stored.Data)
			}
		}
		disk := Disk{around: func(step string, do func() error) error {
			err := do()
			if step == "publish" {
				for range 8 {
					group.Add(1)
					go read()
				}
			}
			return err
		}}
		check(t, disk.Create(file, class, []byte("{}\n"), nil))
		group.Wait()
		if names := listed(t, filepath.Dir(file)); !slices.Equal(names, []string{"record.json"}) {
			t.Fatalf("left %v", names)
		}
	}
}

// ---- writing ----------------------------------------------------------------

var temporaryName = regexp.MustCompile(`^\.record\.json\.tmp-[0-9a-f]{16}$`)

type writer func(Disk, string, Class, []byte, func() error) error

var writers = map[string]struct {
	write writer
	steps []string
}{
	"replace": {Disk.Replace, []string{"create", "write", "sync", "close", "publish", "directory"}},
	"create":  {Disk.Create, []string{"create", "write", "sync", "close", "publish", "unlink", "directory"}},
}

// The data is durable before it is named, and the name before the write is
// answered done.
func TestAWriteIsDoneOnlyAfterItsDirectorySync(t *testing.T) {
	for name, w := range writers {
		t.Run(name, func(t *testing.T) {
			directory := root(t)
			file := filepath.Join(directory, "record.json")
			var steps []string
			disk := Disk{around: func(step string, do func() error) error {
				steps = append(steps, step)
				_, err := os.Lstat(file)
				named := err == nil
				if want := step == "unlink" || step == "directory"; named != want {
					t.Errorf("%s: record named=%v", step, named)
				}
				if step == "publish" {
					names := listed(t, directory)
					if len(names) != 1 || !temporaryName.MatchString(names[0]) {
						t.Fatalf("temporary: %v", names)
					}
					info := must(os.Lstat(filepath.Join(directory, names[0])))(t)
					if info.Mode() != 0o600 {
						t.Errorf("mode %v", info.Mode())
					}
				}
				return do()
			}}
			check(t, w.write(disk, file, Class{Maximum: 3}, []byte("{}\n"), nil))
			if !slices.Equal(steps, w.steps) {
				t.Errorf("steps %v", steps)
			}
			if got := listed(t, directory); !slices.Equal(got, []string{"record.json"}) {
				t.Errorf("left %v", got)
			}
		})
	}
}

// Every step that can fail answers either refused with the record as it was, or
// unproven.
func TestAFailedStepIsRefusedOrUnproven(t *testing.T) {
	fault := errors.New("step failed")
	for name, w := range writers {
		for _, failing := range w.steps {
			for _, performed := range []bool{false, true} {
				// An open that fails creates nothing.
				if performed && failing == "create" {
					continue
				}
				directory := root(t)
				file := filepath.Join(directory, "record.json")
				exclusive := name == "create"
				if !exclusive {
					put(t, file, "old\n", 0o600)
				}
				disk := Disk{around: func(step string, do func() error) error {
					if step != failing {
						return do()
					}
					// Close the descriptor either way, so the test leaks none.
					if performed || step == "close" {
						_ = do()
					}
					return fault
				}}
				err := w.write(disk, file, Class{Maximum: 4}, []byte("new\n"), nil)
				kind, unchanged := failure.Refused, true
				switch failing {
				case "publish", "unlink", "directory":
					kind, unchanged = failure.Unknown, false
				}
				if !errors.Is(err, fault) || failure.Of(err) != kind {
					t.Errorf("%s %s performed=%v: %v kind %v", name, failing, performed, err, failure.Of(err))
				}
				data, read := os.ReadFile(file)
				before := (exclusive && errors.Is(read, fs.ErrNotExist)) || string(data) == "old\n"
				if unchanged && !before {
					t.Errorf("%s %s: refused but the record changed: %q", name, failing, data)
				}
				if unchanged {
					if names := listed(t, directory); slices.ContainsFunc(names, temporaryName.MatchString) {
						t.Errorf("%s %s: temporary left %v", name, failing, names)
					}
				}
			}
		}
	}
}

func TestATemporaryThatCannotBeDiscardedStaysRefused(t *testing.T) {
	directory := root(t)
	file := filepath.Join(directory, "record.json")
	disk := Disk{around: func(step string, do func() error) error {
		if step == "write" || step == "discard" {
			return errors.New(step)
		}
		return do()
	}}
	if err := disk.Replace(file, Class{Maximum: 4}, []byte("new\n"), nil); failure.Of(err) != failure.Refused {
		t.Error(err)
	}
	if names := listed(t, directory); len(names) != 1 || !temporaryName.MatchString(names[0]) {
		t.Errorf("%v", names)
	}
	if _, found, err := (Disk{}).Read(file, Defaults().SessionClass()); found || err != nil {
		t.Errorf("a leftover is not a record: %v %v", found, err)
	}
}

// A link that says the name is taken proves nothing when the name may be this
// write's own.
func TestATakenNameIsRefusedOnlyForAnotherRecord(t *testing.T) {
	for _, linked := range []bool{true, false} {
		directory := root(t)
		file := filepath.Join(directory, "record.json")
		disk := Disk{around: func(step string, do func() error) error {
			if step != "publish" {
				return do()
			}
			if linked {
				check(t, do())
			}
			return &os.LinkError{
				Op:  "link",
				Err: unix.EEXIST,
			}
		}}
		err := disk.Create(file, Class{Maximum: 4}, []byte("new\n"), nil)
		if errors.Is(err, ErrExists) || failure.Of(err) != failure.Unknown {
			t.Errorf("linked=%v: %v kind %v", linked, err, failure.Of(err))
		}
		want := []string{}
		if linked {
			want = []string{"record.json"}
		}
		if names := listed(t, directory); !slices.Equal(names, want) {
			t.Errorf("linked=%v: left %v", linked, names)
		}
	}
}

func TestWriteBoundsChecksAndExclusivity(t *testing.T) {
	refusal := document.Code("CONTEXT_ADMISSION_LEASE_MISMATCH")
	for name, w := range writers {
		directory := root(t)
		file := filepath.Join(directory, "record.json")
		class := Class{
			Oversized: "CONTEXT_STATE_OVERSIZED",
			Maximum:   4,
		}
		err := w.write(Disk{}, file, class, []byte("large"), nil)
		if err == nil || err.Error() != class.Oversized || failure.Of(err) != failure.Refused {
			t.Errorf("%s over budget: %v", name, err)
		}
		err = w.write(Disk{}, file, class, []byte("new\n"), func() error { return refusal })
		if !errors.Is(err, refusal) || err.Error() != refusal.Error() || failure.Of(err) != failure.Refused {
			t.Errorf("%s check: %v", name, err)
		}
		if names := listed(t, directory); len(names) != 0 {
			t.Errorf("%s: refused but wrote %v", name, names)
		}
		check(t, w.write(Disk{}, file, class, []byte("new\n"), func() error { return nil }))
		err = w.write(Disk{}, file, class, []byte("two\n"), nil)
		data := must(os.ReadFile(file))(t)
		if name == "create" {
			if err != ErrExists || failure.Of(err) != failure.Refused || string(data) != "new\n" {
				t.Errorf("create again: %v %q", err, data)
			}
		} else if err != nil || string(data) != "two\n" {
			t.Errorf("replace: %v %q", err, data)
		}
		if names := listed(t, directory); !slices.Equal(names, []string{"record.json"}) {
			t.Errorf("%s: %v", name, names)
		}
		if err := w.write(Disk{}, filepath.Join(directory, "none", "record.json"), class, []byte("new\n"), nil); failure.Of(err) != failure.Refused {
			t.Errorf("%s without a directory: %v", name, err)
		}
	}
}

func TestDirectoryIsPrivate(t *testing.T) {
	base := root(t)
	mode := func(path string) os.FileMode { return must(os.Lstat(path))(t).Mode().Perm() }
	made := filepath.Join(base, "a", "b")
	check(t, Disk{}.Directory(made))
	if mode(made) != 0o700 || mode(filepath.Dir(made)) != 0o700 {
		t.Errorf("made %v %v", mode(made), mode(filepath.Dir(made)))
	}
	check(t, os.Chmod(made, 0o755))
	check(t, Disk{}.Directory(made))
	if mode(made) != 0o700 {
		t.Errorf("repaired %v", mode(made))
	}
	link := filepath.Join(base, "link")
	check(t, os.Symlink(made, link))
	file := filepath.Join(base, "file")
	put(t, file, "x", 0o600)
	for path, code := range map[string]string{
		link:                     unsafeDirectory,
		file:                     unsafeDirectory,
		filepath.Join(file, "c"): writeRefused,
	} {
		err := Disk{}.Directory(path)
		if err == nil || err.Error() != code || failure.Of(err) != failure.Refused {
			t.Errorf("%s: %v want %s", path, err, code)
		}
	}
}

// ---- a whole tree -----------------------------------------------------------

type entry struct {
	path      string
	text      string
	mode      os.FileMode
	directory bool
}

func expected(t *testing.T) []entry {
	t.Helper()
	var out []entry
	for _, row := range retained.Section(t, retained.Rows(t, "tree"), "entries") {
		_, file := row["text"]
		out = append(out, entry{retained.Text(row["path"]), retained.Text(row["text"]), os.FileMode(row["mode"].(float64)), !file})
	}
	return out
}

func snapshot(t *testing.T, directory string) []entry {
	t.Helper()
	var out []entry
	var walk func(string)
	walk = func(at string) {
		for _, name := range listed(t, filepath.Join(directory, at)) {
			relative := filepath.Join(at, name)
			full := filepath.Join(directory, relative)
			info := must(os.Lstat(full))(t)
			if info.IsDir() {
				out = append(out, entry{
					path:      relative,
					mode:      info.Mode().Perm(),
					directory: true,
				})
				walk(relative)
				continue
			}
			out = append(out, entry{
				path: relative,
				mode: info.Mode().Perm(),
				text: string(must(os.ReadFile(full))(t)),
			})
		}
	}
	walk("")
	return out
}

// rewritten reads a record of each kind and spells what it read again.
var rewritten = map[string]func(any, session.Binding) ([]byte, error){
	"session": func(v any, b session.Binding) ([]byte, error) {
		s, err := document.DecodeSession(v, b)
		if err != nil {
			return nil, err
		}
		return document.EncodeSession(s)
	},
	"checkpoint": func(v any, b session.Binding) ([]byte, error) {
		e, err := document.DecodeCheckpoint(v, b, Defaults().Content)
		if err != nil {
			return nil, err
		}
		return document.EncodeCheckpoint(e, Defaults().Content)
	},
	"source": func(v any, b session.Binding) ([]byte, error) {
		o, err := document.DecodeOriginal(v, b)
		if err != nil {
			return nil, err
		}
		return retained.Original(o), nil
	},
	"summary": func(v any, b session.Binding) ([]byte, error) {
		s, err := document.DecodeSummary(v, b, Defaults().Content)
		if err != nil {
			return nil, err
		}
		return retained.Summary(s), nil
	},
	"attempt": func(v any, b session.Binding) ([]byte, error) {
		a, err := document.DecodeAttempt(v, b)
		if err != nil {
			return nil, err
		}
		return retained.Attempt(a), nil
	},
	"retirement": func(v any, b session.Binding) ([]byte, error) {
		r, err := document.DecodeRetirement(v, b)
		if err != nil {
			return nil, err
		}
		return retained.Retirement(r), nil
	},
	"admission": func(v any, _ session.Binding) ([]byte, error) {
		a, err := document.DecodeAdmission(v)
		if err != nil {
			return nil, err
		}
		return document.EncodeAdmission(a)
	},
	"lease": func(v any, _ session.Binding) ([]byte, error) {
		l, err := document.DecodeLease(v)
		if err != nil {
			return nil, err
		}
		return document.EncodeLease(l)
	},
	"completion": func(v any, b session.Binding) ([]byte, error) {
		c, err := document.DecodeCompletion(v, b, "operation-1")
		if err != nil {
			return nil, err
		}
		return document.EncodeCompletion(c)
	},
	"publication": func(v any, b session.Binding) ([]byte, error) {
		p, sum, err := document.DecodePublication(v, b, Defaults().Content)
		if err != nil {
			return nil, err
		}
		if document.Digest(p.Value()) != sum {
			return nil, document.Code("digest changed")
		}
		return retained.Publication(p.Value()), nil
	},
}

// Go reads the tree TypeScript wrote and writes every record back unchanged.
func TestRewritesTheTypeScriptTreeUnchanged(t *testing.T) {
	directory, binding, limits := root(t), retained.RecordBinding(t), Defaults()
	for _, e := range expected(t) {
		path := filepath.Join(directory, e.path)
		if e.directory {
			check(t, os.Mkdir(path, e.mode))
		} else {
			put(t, path, e.text, e.mode)
		}
	}
	seen := map[string]bool{}
	for _, e := range expected(t) {
		if e.directory {
			continue
		}
		name, parent := filepath.Base(e.path), filepath.Base(filepath.Dir(e.path))
		kind, class := "", Class{}
		switch {
		case name == "session.json":
			kind, class = "session", limits.SessionClass()
		case name == "retirement.json":
			kind, class = "retirement", limits.RetirementClass()
		case strings.HasPrefix(name, "completion-"):
			kind, class = "completion", limits.CompletionClass()
		case parent == "epochs" || parent == "boundaries":
			kind, class = "admission", limits.AdmissionClass()
		case strings.HasPrefix(name, "publication-"):
			kind, class = "publication", limits.PublicationClass()
		case parent == "checkpoints":
			kind, class = "checkpoint", limits.CheckpointClass()
		case parent == "sources":
			kind, class = "source", limits.OriginalClass()
		case parent == "summaries":
			kind, class = "summary", limits.SummaryClass()
		case parent == "summary-attempts":
			kind, class = "attempt", limits.AttemptClass()
		default:
			t.Fatalf("unknown record %s", e.path)
		}
		seen[kind] = true
		path := filepath.Join(directory, e.path)
		stored, found, err := Disk{}.Read(path, class)
		if err != nil || !found {
			t.Fatalf("%s: %v %v", e.path, found, err)
		}
		data, err := rewritten[kind](stored.Value, binding)
		check(t, err)
		check(t, Disk{}.Replace(path, class, data, nil))
	}
	// The lock is released in the tree, so it is the one kind left over.
	if len(seen) != len(rewritten)-1 {
		t.Errorf("tree holds %v", seen)
	}
	if got := snapshot(t, directory); !slices.Equal(got, expected(t)) {
		t.Errorf("rewritten:\n%v\nwant\n%v", got, expected(t))
	}
	lock := retained.Text(retained.Rows(t, "tree")["locks"].([]any)[0])
	lease, err := document.DecodeLease(retained.Parsed(t, lock))
	check(t, err)
	if again := must(document.EncodeLease(lease))(t); string(again) != lock {
		t.Errorf("lease %s", again)
	}
}

// Go performs the calls the TypeScript test made and leaves the same bytes, so
// TypeScript reads what Go wrote.
func TestWritesTheTreeTypeScriptWrites(t *testing.T) {
	tree := retained.Rows(t, "tree")
	inputs := retained.Section(t, tree, "inputs")[0]
	sessions := tree["sessions"].([]any)
	binding := retained.RecordBinding(t)
	request, ok := session.ReadRequest(inputs["request"])
	if !ok {
		t.Fatal("request")
	}
	directory, limits, disk := root(t), Defaults(), Disk{}
	layout := Layout{directory}
	in := func(path string) string {
		check(t, disk.Directory(path))
		return path
	}
	in(layout.Tasks())
	in(layout.Task(binding))
	value := func(name string) any { return retained.Parsed(t, inputs[name]) }

	current := session.New(binding)
	saved := 0
	save := func(next session.Session, err error) {
		t.Helper()
		check(t, err)
		current = next
		data := must(document.EncodeSession(current))(t)
		check(t, disk.Replace(layout.Session(binding), limits.SessionClass(), data, nil))
		if string(data) != retained.Text(sessions[saved]) {
			t.Fatalf("save %d: %s want %s", saved, data, sessions[saved])
		}
		saved++
	}
	save(current, nil)

	lockPath := must(layout.Lease(document.BindingKey(binding)))(t)
	lease := must(document.EncodeLease(document.Lease{
		ProcessID:         4242,
		ProcessInstanceID: strings.Repeat("a", 32),
		Token:             strings.Repeat("0", 32),
	}))(t)
	check(t, disk.Create(lockPath, limits.LeaseClass(), lease, nil))
	if string(lease) != retained.Text(tree["locks"].([]any)[0]) {
		t.Errorf("lease %s", lease)
	}
	in(layout.Epochs(binding))
	in(layout.Boundaries(binding))
	admission := session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     request,
	}
	for _, path := range []string{
		filepath.Join(layout.Epochs(binding), "1.json"),
		filepath.Join(layout.Boundaries(binding), document.BoundaryKey(request.Source, request.SourceBoundary)+".json"),
	} {
		check(t, disk.Create(path, limits.AdmissionClass(), must(document.EncodeAdmission(admission))(t), nil))
	}
	save(retained.Begun(current, request), nil)
	save(current.RequestCheckpoint())
	save(current.MarkSummaryDispatchObserved())

	attempt := looseAttempt(value("attempt"))
	check(t, disk.Replace(Keyed(in(layout.Attempts(binding)), attempt.OperationID), limits.AttemptClass(),
		retained.Attempt(attempt), nil))
	original := retained.LooseOriginal(value("source"))
	check(t, disk.Create(Keyed(in(layout.Originals(binding)), original.OperationID), limits.OriginalClass(),
		retained.Original(original), nil))
	summary := looseSummary(t, value("summary"))
	check(t, disk.Replace(Keyed(in(layout.Summaries(binding)), summary.OperationID), limits.SummaryClass(),
		retained.Summary(summary), nil))

	m := retained.Members(inputs["metadata"])
	envelope := must(session.NewEnvelope(current, summary.Content, session.Metadata{
		CheckpointID:        retained.Text(m["checkpointId"]),
		ProviderOperationID: retained.Text(m["providerOperationId"]),
		ParentCheckpointID:  retained.Optional(m["parentCheckpointId"]),
		SourceCursor:        retained.Text(m["sourceCursor"]),
		CreatedAt:           m["createdAt"].(float64),
	}))(t)
	if got := string(session.Encode(envelope.Value())); got != retained.Text(inputs["envelope"]) {
		t.Fatalf("envelope %s", got)
	}
	save(current.RecordValidatedCheckpoint(envelope.Identity()))

	checkpoints := in(layout.Checkpoints(binding))
	intent := retained.Publication(document.Publication{
		Checkpoint: envelope,
		Expected: document.Expected{
			Source:       original,
			SourceSHA256: document.Digest(retained.OriginalValue(original)),
			SourceEpoch:  1,
			Policy:       document.Policy(limits),
		},
	}.Value())
	check(t, disk.Create(layout.Publication(binding, envelope.OperationID), limits.PublicationClass(), intent, nil))
	check(t, disk.Create(Keyed(checkpoints, envelope.CheckpointID), limits.CheckpointClass(),
		must(document.EncodeCheckpoint(envelope, limits.Content))(t), nil))
	save(current.MarkCheckpointStored())
	save(retained.Offered(current), nil)
	save(retained.Confirmed(current, "host-ref-1"), nil)
	save(current.MarkOldEpochRetired())
	retirement := retained.LooseRetirement(value("retirement"))
	check(t, disk.Replace(layout.Retirement(binding), limits.RetirementClass(), retained.Retirement(retirement), nil))
	save(current.ActivateNextEpoch())
	check(t, disk.Create(layout.Completion(binding, request.OperationID), limits.CompletionClass(),
		must(document.EncodeCompletion(document.Completion{
			Admission:        admission,
			CheckpointID:     envelope.CheckpointID,
			CheckpointSHA256: document.Digest(envelope.Value()),
		}))(t), nil))

	second := envelope
	second.CheckpointID, second.CreatedAt = "checkpoint-2", 1_790_000_000_001
	attached := must(session.AttachSummarizer(second, retained.Members(value("summarized"))["summarizer"], limits.Content))(t)
	check(t, disk.Create(Keyed(checkpoints, attached.CheckpointID), limits.CheckpointClass(),
		must(document.EncodeCheckpoint(attached, limits.Content))(t), nil))
	check(t, os.Remove(lockPath))

	if saved != len(sessions) {
		t.Errorf("%d of %d saves", saved, len(sessions))
	}
	got := snapshot(t, directory)
	want := expected(t)
	if len(got) != len(want) {
		t.Fatalf("%d entries want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%+v\nwant %+v", got[i], want[i])
		}
	}
}

func looseAttempt(value any) session.Attempt {
	f := retained.Members(value)
	return session.Attempt{
		OperationID:     retained.Text(f["operationId"]),
		Binding:         retained.LooseBinding(f["binding"]),
		Source:          session.Source(retained.Text(f["source"])),
		SourceBoundary:  retained.Text(f["sourceBoundary"]),
		Phase:           session.Progress(retained.Text(f["phase"])),
		ConversationURL: retained.Optional(f["conversationUrl"]),
		TurnUserID:      retained.Optional(f["turnUserId"]),
		TurnAssistantID: retained.Optional(f["turnAssistantId"]),
	}
}

func looseSummary(t *testing.T, value any) session.Summary {
	t.Helper()
	f := retained.Members(value)
	return session.Summary{
		OperationID:         retained.Text(f["operationId"]),
		Binding:             retained.LooseBinding(f["binding"]),
		ProviderOperationID: retained.Text(f["providerOperationId"]),
		SourceCursor:        retained.Text(f["sourceCursor"]),
		Content:             retained.LooseContent(t, f["content"]),
	}
}
