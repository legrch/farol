package recovery_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

type emptyRecoveryTestInput struct{ *bytes.Buffer }
type emptyRecoveryTestOutput struct{ *bytes.Buffer }

func (emptyRecoveryTestInput) SetReadDeadline(time.Time) error   { return nil }
func (emptyRecoveryTestOutput) SetWriteDeadline(time.Time) error { return nil }

func TestEmptyRecoveryPreparationCommandRejectsInvalidInputBeforeEffects(t *testing.T) {
	args := []string{"--profile", "synthetic", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
	for _, raw := range []string{"", `{` + "\n", `{"unknown":true}` + "\n", `{"OwnerID":"one","ownerid":"two"}` + "\n", `{"Profile":{"ProfileID":"other"}}` + "\n", string(bytes.Repeat([]byte("x"), 65538)) + "\n"} {
		var out, diagnostics bytes.Buffer
		if code := runEmptyRecoveryPreparation(args, emptyRecoveryTestInput{bytes.NewBufferString(raw)}, emptyRecoveryTestOutput{&out}, &diagnostics); code != 2 || out.Len() != 0 {
			t.Fatal("malformed request reached preparation", code)
		}
	}
}

func TestEmptyRecoveryPreparationDevScopeBeforeIO(t *testing.T) {
	for _, name := range []string{"Farol Dev", "Farol DEV"} {
		root := "/private/tmp/" + name + "/farol-state/go-core"
		if !(profile.ValidPath(root) && recoverydomain.DevRoot(root)) {
			t.Fatal("qualified Dev namespace refused", name)
		}
	}
	for _, root := range []string{
		"/Users/owner/Library/Application Support/io.github.legrch.farol/farol-state/go-core",
		"/Users/owner/Library/Application Support/Farol/farol-state/go-core",
		"/private/tmp/Farol Dev/go-core",
		"/private/tmp/Farol Dev/farol-state/../farol-state/go-core",
		"/private/tmp/Farol Dev copy/farol-state/go-core",
	} {
		args := []string{"--profile", "synthetic", "--profile-root", root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
		var diagnostics bytes.Buffer
		if (profile.ValidPath(root) && recoverydomain.DevRoot(root)) || runEmptyRecoveryPreparation(args, panicEmptyRecoveryIO{}, panicEmptyRecoveryIO{}, &diagnostics) != 2 {
			t.Fatal("non-Dev root passed effectful CLI admission", root)
		}
	}
}

type panicEmptyRecoveryIO struct{}

func (panicEmptyRecoveryIO) Read([]byte) (int, error) { panic("input touched before scope admission") }
func (panicEmptyRecoveryIO) Write([]byte) (int, error) {
	panic("output touched before scope admission")
}
func (panicEmptyRecoveryIO) SetReadDeadline(time.Time) error {
	panic("input deadline touched before scope admission")
}
func (panicEmptyRecoveryIO) SetWriteDeadline(time.Time) error {
	panic("output deadline touched before scope admission")
}

func TestInstalledEmptyRecoveryPreparationScopeBeforeIO(t *testing.T) {
	for _, root := range []string{
		"/private/tmp/Farol Dev/farol-state/go-core",
		"/private/tmp/Farol DEV/farol-state/go-core",
		"/private/tmp/Farol/farol-state/go-core",
		"/private/tmp/Farol copy/farol-state/go-core",
		"/private/tmp/Farol/go-core",
		"/private/tmp/Farol/farol-state/../farol-state/go-core",
	} {
		args := []string{"--profile", "synthetic", "--profile-root", root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
		var diagnostics bytes.Buffer
		if (profile.ValidPath(root) && recoverydomain.InstalledRoot(root)) || runInstalledEmptyRecoveryPreparation(args, panicEmptyRecoveryIO{}, panicEmptyRecoveryIO{}, &diagnostics) != 2 {
			t.Fatal("non-installed namespace reached IO", root)
		}
	}
	if root := "/private/tmp/io.github.legrch.farol/farol-state/go-core"; !(profile.ValidPath(root) && recoverydomain.InstalledRoot(root)) {
		t.Fatal("fixed installed namespace refused")
	}
}

// emptyRecoveryDeadlineStream records each deadline a preparation sets and
// whether it closed the stream; it is not an *os.File, so it is used directly.
type emptyRecoveryDeadlineStream struct {
	*bytes.Buffer
	read, write []time.Time
	closes      int
}

func (s *emptyRecoveryDeadlineStream) SetReadDeadline(at time.Time) error {
	s.read = append(s.read, at)
	return nil
}
func (s *emptyRecoveryDeadlineStream) SetWriteDeadline(at time.Time) error {
	s.write = append(s.write, at)
	return nil
}
func (s *emptyRecoveryDeadlineStream) Close() error { s.closes++; return nil }

// Both preparations: refusals before any effect are silent with exit 2 and an
// untouched stdout, the frame needs its newline, a stream without deadlines is
// refused before it is read, the read and write deadlines are the one deadline
// captured when the command starts, and the caller's streams are never closed.
// The installed preparation admits only its own exact installed modes.
func TestEmptyRecoveryPreparationRefusalBytesBeforeEffects(t *testing.T) {
	args := func(root string) []string {
		return []string{"--profile", "p1", "--profile-root", root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
	}
	zero := "[" + strings.TrimSuffix(strings.Repeat("0,", 32), ",") + "]"
	for _, c := range []struct {
		name      string
		installed bool
		frame     string
	}{
		{"no-newline", false, "{}"},
		{"empty-line", false, "\n"},
		{"trailing", false, "{} {}\n"},
		{"duplicate", false, `{"OwnerID":"a","OwnerID":"b"}` + "\n"},
		{"oversize", false, `"` + strings.Repeat("x", 65535) + `"` + "\n"},
		{"dev-installed-empty", false, `{"InstalledEmpty":true}` + "\n"},
		{"dev-installed-preserved", false, `{"InstalledPreserved":true}` + "\n"},
		{"installed-neither", true, "{}\n"},
		{"installed-both", true, `{"InstalledEmpty":true,"InstalledPreserved":true}` + "\n"},
		{"installed-unacknowledged", true, `{"InstalledEmpty":true,"UnacknowledgedDev":true}` + "\n"},
		{"installed-interrupted", true, `{"InstalledEmpty":true,"Interrupted":{"OriginalHandoffID":"h","ExpectedACKDigest":` + zero + `}}` + "\n"},
		{"installed-mutations", true, `{"InstalledPreserved":true,"Mutations":[{"Key":"k"}]}` + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, run := "/nonexistent/Farol Dev/farol-state/go-core", runEmptyRecoveryPreparation
			if c.installed {
				root, run = "/nonexistent/io.github.legrch.farol/farol-state/go-core", runInstalledEmptyRecoveryPreparation
			}
			in := &emptyRecoveryDeadlineStream{Buffer: bytes.NewBufferString(c.frame)}
			out := &emptyRecoveryDeadlineStream{Buffer: &bytes.Buffer{}}
			var diagnostics bytes.Buffer
			if code := run(args(root), in, out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.Len() != 0 || in.closes != 0 || out.closes != 0 {
				t.Fatalf("= %d, stdout %q, diagnostics %q, closes %d/%d", code, out.String(), diagnostics.String(), in.closes, out.closes)
			}
		})
	}
	// A stream without deadline methods is refused before it is read or written.
	for _, run := range []func([]string, io.Reader, io.Writer, io.Writer) int{runEmptyRecoveryPreparation, runInstalledEmptyRecoveryPreparation} {
		for name, pair := range map[string]struct {
			in  io.Reader
			out io.Writer
		}{
			"input-without-deadline":  {bytes.NewBufferString("{}\n"), &emptyRecoveryDeadlineStream{Buffer: &bytes.Buffer{}}},
			"output-without-deadline": {&emptyRecoveryDeadlineStream{Buffer: bytes.NewBufferString("{}\n")}, &bytes.Buffer{}},
		} {
			root := "/nonexistent/Farol Dev/farol-state/go-core"
			if reflect.ValueOf(run).Pointer() == reflect.ValueOf(runInstalledEmptyRecoveryPreparation).Pointer() {
				root = "/nonexistent/io.github.legrch.farol/farol-state/go-core"
			}
			var diagnostics bytes.Buffer
			if code := run(args(root), pair.in, pair.out, &diagnostics); code != 2 || diagnostics.Len() != 0 {
				t.Fatalf("%s = %d, %q", name, code, diagnostics.String())
			}
			if r, ok := pair.in.(*bytes.Buffer); ok && r.Len() != 3 {
				t.Fatalf("%s: input read before its deadline was set", name)
			}
			if w, ok := pair.out.(*emptyRecoveryDeadlineStream); ok && w.Len() != 0 {
				t.Fatalf("%s: output written", name)
			}
		}
	}
	// A regular-file stdin is neither a pipe nor a socket: refused, and the
	// caller's file stays open.
	file, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("{}\n"); err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	if code := runEmptyRecoveryPreparation(args("/nonexistent/Farol Dev/farol-state/go-core"), file, &emptyRecoveryDeadlineStream{Buffer: &bytes.Buffer{}}, &diagnostics); code != 2 || diagnostics.Len() != 0 {
		t.Fatalf("regular file = %d, %q", code, diagnostics.String())
	}
	if _, err := file.Stat(); err != nil {
		t.Fatal("caller's stdin closed", err)
	}
	// One deadline, captured at entry, bounds both directions.
	deadline := time.Now().Add(time.Hour).Round(0)
	in := &emptyRecoveryDeadlineStream{Buffer: bytes.NewBufferString("{}\n")}
	out := &emptyRecoveryDeadlineStream{Buffer: &bytes.Buffer{}}
	if code := runEmptyRecoveryPreparationDeadline(args("/nonexistent/Farol Dev/farol-state/go-core"), in, out, &diagnostics, deadline); code != 1 || diagnostics.String() != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || out.Len() != 0 {
		t.Fatalf("absent root = %d, %q, %q", code, diagnostics.String(), out.String())
	}
	if len(in.read) != 1 || !in.read[0].Equal(deadline) || len(out.write) != 1 || !out.write[0].Equal(deadline) || len(in.write) != 0 || len(out.read) != 0 {
		t.Fatalf("deadlines = %v / %v", in.read, out.write)
	}
	for _, run := range []func([]string, io.Reader, io.Writer, io.Writer) int{runEmptyRecoveryPreparation, runInstalledEmptyRecoveryPreparation} {
		root, frame := "/nonexistent/Farol Dev/farol-state/go-core", "{}\n"
		if reflect.ValueOf(run).Pointer() == reflect.ValueOf(runInstalledEmptyRecoveryPreparation).Pointer() {
			root, frame = "/nonexistent/io.github.legrch.farol/farol-state/go-core", `{"InstalledEmpty":true}`+"\n"
		}
		in := &emptyRecoveryDeadlineStream{Buffer: bytes.NewBufferString(frame)}
		out := &emptyRecoveryDeadlineStream{Buffer: &bytes.Buffer{}}
		diagnostics.Reset()
		before := time.Now()
		code := run(args(root), in, out, &diagnostics)
		after := time.Now()
		if code != 1 || diagnostics.String() != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || out.Len() != 0 || in.closes != 0 || out.closes != 0 {
			t.Fatalf("%s = %d, %q, %q", root, code, diagnostics.String(), out.String())
		}
		if len(in.read) != 1 || len(out.write) != 1 || !in.read[0].Equal(out.write[0]) || in.read[0].Before(before.Add(5*time.Second)) || in.read[0].After(after.Add(5*time.Second)) {
			t.Fatalf("%s deadlines = %v / %v", root, in.read, out.write)
		}
	}
}

// The root namespaces moved to the Chat domain, which may not use
// path/filepath. Behind the profile-path validation every caller applies
// first, they answer exactly as the original filepath-based predicates did.
func TestEmptyRecoveryRootNamespacesMatchTheirFilepathOriginal(t *testing.T) {
	originalDev := func(root string) bool {
		if !profile.ValidPath(root) || filepath.Base(root) != "go-core" {
			return false
		}
		state := filepath.Dir(root)
		if filepath.Base(state) != "farol-state" {
			return false
		}
		name := filepath.Base(filepath.Dir(state))
		return name == "Farol Dev" || name == "Farol DEV"
	}
	originalInstalled := func(root string) bool {
		if !profile.ValidPath(root) || filepath.Base(root) != "go-core" {
			return false
		}
		state := filepath.Dir(root)
		return filepath.Base(state) == "farol-state" && filepath.Base(filepath.Dir(state)) == "io.github.legrch.farol"
	}
	var roots []string
	for _, parent := range []string{"", "/private/tmp", "/Users/owner/Library/Application Support", "/a/../b", "/x//y", "relative", "/tmp/\x01"} {
		for _, namespace := range []string{"Farol Dev", "Farol DEV", "Farol dev", "Farol", "io.github.legrch.farol", "io.github.legrch.farol.dev", "Farol Dev copy", ".", ".."} {
			for _, state := range []string{"farol-state", "farol-state/", "state", "farol-state/../farol-state"} {
				for _, leaf := range []string{"go-core", "go-core/", "go-core/.", "other", ""} {
					roots = append(roots, parent+"/"+namespace+"/"+state+"/"+leaf, namespace+"/"+state+"/"+leaf)
				}
			}
		}
	}
	roots = append(roots, "", "/", "/go-core", "/farol-state/go-core", "//farol-state/go-core", "/Farol Dev/farol-state/go-core\x00")
	for _, root := range roots {
		if got, want := profile.ValidPath(root) && recoverydomain.DevRoot(root), originalDev(root); got != want {
			t.Errorf("Dev %q = %v, original %v", root, got, want)
		}
		if got, want := profile.ValidPath(root) && recoverydomain.InstalledRoot(root), originalInstalled(root); got != want {
			t.Errorf("installed %q = %v, original %v", root, got, want)
		}
	}
}
